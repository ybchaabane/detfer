package worker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"remote-xfer/internal/engine/rsync"
	"remote-xfer/internal/pathenv"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
	"remote-xfer/internal/verify"
)

type Service struct{ Store *store.FileStore }

func (s Service) Run(ctx context.Context, id string) error {
	job, err := s.Store.Get(id)
	if err != nil {
		return err
	}
	if err := s.transition(job, store.Authenticating, "worker started"); err != nil {
		return err
	}
	source, destination, err := ResolvePaths(job.Spec)
	if err != nil {
		job.Error = err.Error()
		job.UpdatedAt = time.Now()
		_ = s.Store.Save(job)
		return s.transition(job, store.Failed, "configured path expansion failed")
	}
	var session *verify.Session
	if job.Spec.Verify {
		session, err = verify.OpenSession(ctx, process.OSRunner{}, job.Spec.ManagedConfig, source)
		if err != nil {
			return s.fail(job, err, "verification SSH session failed")
		}
		defer session.Close()
	}
	options := rsync.Options{Contents: job.Spec.Contents, Progress: true}
	if session != nil {
		options.ControlPath = session.Socket
	}
	cmd := rsync.RemotePullWithOptions(job.Spec.ManagedConfig, source, destination, options).Exec(ctx)
	progressOutput := &progressWriter{store: s.Store, id: id}
	cmd.Stdout = progressOutput
	cmd.Stderr = &logWriter{store: s.Store, id: id, stream: "stderr"}
	if err := cmd.Start(); err != nil {
		job, _ = s.Store.Get(id)
		job.Error = err.Error()
		job.UpdatedAt = time.Now()
		_ = s.Store.Save(job)
		return s.transition(job, store.Failed, "rsync failed to start")
	}
	job, _ = s.Store.Get(id)
	if err := s.transition(job, store.Running, "rsync started"); err != nil {
		_ = cmd.Process.Kill()
		return err
	}
	err = cmd.Wait()
	_ = progressOutput.Flush()
	job, getErr := s.Store.Get(id)
	if getErr != nil {
		return getErr
	}
	if job.State == store.Cancelled {
		return nil
	}
	if err == nil {
		if session != nil {
			if e := s.transition(job, store.Verifying, "transfer finished; checking SHA-256 manifests"); e != nil {
				return e
			}
			summary, verifyErr := verify.Compare(ctx, process.OSRunner{}, job.Spec.ManagedConfig, source, destination, job.Spec.Contents, session.Socket)
			job, _ = s.Store.Get(id)
			if job.State == store.Cancelled {
				return nil
			}
			if verifyErr != nil {
				return s.fail(job, verifyErr, "SHA-256 verification failed")
			}
			job.Verification = &store.Verification{Algorithm: "sha256", Files: summary.Files, Directories: summary.Directories, Symlinks: summary.Symlinks, CheckedAt: time.Now()}
			job.UpdatedAt = time.Now()
			if e := s.Store.Save(job); e != nil {
				return e
			}
		}
		job, _ = s.Store.Get(id)
		if job.State == store.Cancelled {
			return nil
		}
		return s.transition(job, store.Completed, "transfer completed")
	}
	exitCode := 1
	if exitErr, ok := err.(*exec.ExitError); ok {
		exitCode = exitErr.ExitCode()
	}
	job.ExitCode = &exitCode
	job.Error = err.Error()
	job.UpdatedAt = time.Now()
	_ = s.Store.Save(job)
	if exitCode == 255 {
		return s.transition(job, store.AuthRequired, "authentication is required before retry")
	}
	return s.transition(job, store.Failed, fmt.Sprintf("rsync exited with code %d", exitCode))
}

func (s Service) fail(job store.Job, err error, message string) error {
	job.Error = err.Error()
	job.UpdatedAt = time.Now()
	if saveErr := s.Store.Save(job); saveErr != nil {
		return saveErr
	}
	state := store.Failed
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 255 {
		state = store.AuthRequired
	}
	return s.transition(job, state, message)
}

func ResolvePaths(spec protocol.TransferSpec) (string, string, error) {
	if spec.SourceRoot == "" && spec.DestinationRoot == "" {
		return spec.Source, spec.Destination, nil
	}
	if spec.SourceRoot == "" || spec.SourcePath == "" || spec.DestinationRoot == "" || spec.DestinationPath == "" {
		return "", "", fmt.Errorf("transfer path metadata is incomplete")
	}
	sourceRoot, err := pathenv.Expand(spec.SourceRoot)
	if err != nil {
		return "", "", fmt.Errorf("source root: %w", err)
	}
	destinationRoot, err := pathenv.Expand(spec.DestinationRoot)
	if err != nil {
		return "", "", fmt.Errorf("destination root: %w", err)
	}
	sourcePath, err := pathenv.Join(sourceRoot, spec.SourcePath)
	if err != nil {
		return "", "", fmt.Errorf("source path: %w", err)
	}
	destinationPath, err := pathenv.Join(destinationRoot, spec.DestinationPath)
	if err != nil {
		return "", "", fmt.Errorf("destination path: %w", err)
	}
	source := sourcePath
	if p := strings.IndexByte(spec.Source, ':'); p > 0 {
		source = spec.Source[:p] + ":" + source
	}
	return source, destinationPath, nil
}

func (s Service) transition(job store.Job, to store.State, message string) error {
	from := job.State
	job.State = to
	job.UpdatedAt = time.Now()
	if err := s.Store.Save(job); err != nil {
		return err
	}
	return s.Store.AppendEvent(job.ID, store.Event{Time: time.Now(), Type: "state_change", From: from, To: to, Message: message})
}

type logWriter struct {
	store      *store.FileStore
	id, stream string
}

type progressWriter struct {
	store   *store.FileStore
	id      string
	pending string
}

func (w *progressWriter) Write(p []byte) (int, error) {
	if _, err := (&logWriter{store: w.store, id: w.id, stream: "stdout"}).Write(p); err != nil {
		return 0, err
	}
	w.pending += string(p)
	for {
		index := strings.IndexAny(w.pending, "\r\n")
		if index < 0 {
			break
		}
		w.update(w.pending[:index])
		w.pending = w.pending[index+1:]
	}
	return len(p), nil
}

func (w *progressWriter) Flush() error {
	if w.pending != "" {
		w.update(w.pending)
		w.pending = ""
	}
	return nil
}

func (w *progressWriter) update(line string) {
	parsed, ok := rsync.ParseProgress(line)
	if !ok {
		return
	}
	job, err := w.store.Get(w.id)
	if err != nil {
		return
	}
	job.Progress = &store.Progress{BytesTransferred: parsed.BytesTransferred, TotalBytes: parsed.TotalBytes, Percent: parsed.Percent, UpdatedAt: time.Now()}
	job.UpdatedAt = time.Now()
	_ = w.store.Save(job)
}

func (w *logWriter) Write(p []byte) (int, error) {
	if err := w.store.AppendLog(w.id, w.stream, p); err != nil {
		return 0, err
	}
	return len(p), nil
}
