package worker

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"remote-xfer/internal/engine/rsync"
	"remote-xfer/internal/pathenv"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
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
	job, _ = s.Store.Get(id)
	if err := s.transition(job, store.Running, "rsync started"); err != nil {
		return err
	}
	source, destination, err := resolvePaths(job.Spec)
	if err != nil {
		job.Error = err.Error()
		job.UpdatedAt = time.Now()
		_ = s.Store.Save(job)
		return s.transition(job, store.Failed, "configured path expansion failed")
	}
	cmd := rsync.RemotePull(job.Spec.ManagedConfig, source, destination).Exec(ctx)
	cmd.Stdout = &logWriter{store: s.Store, id: id, stream: "stdout"}
	cmd.Stderr = &logWriter{store: s.Store, id: id, stream: "stderr"}
	err = cmd.Run()
	job, getErr := s.Store.Get(id)
	if getErr != nil {
		return getErr
	}
	if job.State == store.Cancelled {
		return nil
	}
	if err == nil {
		if e := s.transition(job, store.Verifying, "transfer finished; verifying"); e != nil {
			return e
		}
		job, _ = s.Store.Get(id)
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

func resolvePaths(spec protocol.TransferSpec) (string, string, error) {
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
	source := sourceRoot + "/" + spec.SourcePath
	if p := strings.IndexByte(spec.Source, ':'); p > 0 {
		source = spec.Source[:p] + ":" + source
	}
	return source, destinationRoot + "/" + spec.DestinationPath, nil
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

func (w *logWriter) Write(p []byte) (int, error) {
	if err := w.store.AppendLog(w.id, w.stream, p); err != nil {
		return 0, err
	}
	return len(p), nil
}
