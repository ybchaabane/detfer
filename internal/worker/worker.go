package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ybchaabane/detfer/internal/engine/rsync"
	"github.com/ybchaabane/detfer/internal/pathenv"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
	"github.com/ybchaabane/detfer/internal/verify"
)

type Service struct{ Store *store.FileStore }

var errStopped = errors.New("job is no longer active")

func (s Service) Run(ctx context.Context, id string) error {
	job, err := s.Store.Get(id)
	if err != nil {
		return err
	}
	if err := s.transition(job, store.Authenticating, "worker started"); err != nil {
		return s.stopped(err)
	}
	source, destination, err := ResolveTransfer(ctx, process.OSRunner{}, job.Spec)
	if err != nil {
		_, _ = s.Store.Update(id, func(j *store.Job) error { j.Error = err.Error(); j.UpdatedAt = time.Now(); return nil })
		return s.stopped(s.transition(job, store.Failed, "configured path expansion failed"))
	}
	if job.Spec.Local {
		if err := ValidateLocalPaths(source, destination); err != nil {
			return s.stopped(s.fail(job, err, "unsafe local copy paths"))
		}
	}
	var session *verify.Session
	if job.Spec.Verify && !job.Spec.Local {
		hop := source
		if job.Spec.Push {
			hop = destination
		}
		session, err = verify.OpenSession(ctx, job.Spec.ManagedConfig, hop)
		if err != nil {
			return s.stopped(s.fail(job, err, "verification SSH session failed"))
		}
		_, err = s.Store.Update(id, func(j *store.Job) error {
			j.VerifyDir = session.Dir()
			j.SSHPID = session.PID
			j.SSHStart = session.Start
			return nil
		})
		if err != nil {
			_ = session.Close()
			return err
		}
	}
	closeSession := func() error {
		if session == nil {
			return nil
		}
		owned := session
		session = nil
		closeErr := owned.Close()
		_, updateErr := s.Store.Update(id, func(j *store.Job) error { j.VerifyDir = ""; return nil })
		return errors.Join(closeErr, updateErr)
	}
	defer func() { _ = closeSession() }()
	if err := rsync.ValidateFlags(job.Spec.Exclude, job.Spec.BWLimit); err != nil {
		return s.stopped(s.fail(job, err, "invalid rsync flags"))
	}
	if err := recheckTransfer(ctx, job.Spec, source, destination); err != nil {
		return s.stopped(s.fail(job, err, "path changed after confinement check"))
	}
	options := rsync.Options{Contents: job.Spec.Contents, Progress: true, VerboseSSH: !job.Spec.Local, Exclude: job.Spec.Exclude, BWLimit: job.Spec.BWLimit, Compress: job.Spec.Compress, Checksum: job.Spec.Checksum}
	if session != nil {
		options.ControlPath = session.Socket
	}
	command := rsync.RemotePullWithOptions(job.Spec.ManagedConfig, source, destination, options)
	if job.Spec.Push {
		command = rsync.RemotePushWithOptions(job.Spec.ManagedConfig, source, destination, options)
	}
	if job.Spec.Local {
		command = rsync.LocalCopyWithOptions(source, destination, options)
	}
	cmd := command.Exec(ctx)
	process.DetachOnParentDeath(cmd)
	hop := newHopAuth()
	progressOutput := &progressWriter{store: s.Store, id: id, hop: hop}
	cmd.Stdout = progressOutput
	stderrOutput := &logWriter{store: s.Store, id: id, stream: "stderr", captureDiagnostic: true, hop: hop, filterSSHDebug: !job.Spec.Local}
	cmd.Stderr = stderrOutput
	if err := cmd.Start(); err != nil {
		err = errors.Join(err, closeSession())
		job, _ = s.Store.Get(id)
		_, _ = s.Store.Update(id, func(j *store.Job) error { j.Error = err.Error(); j.UpdatedAt = time.Now(); return nil })
		return s.stopped(s.transition(job, store.Failed, "rsync failed to start"))
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	rsyncStart, alive, identityErr := process.Identity(cmd.Process.Pid)
	finished := false
	if identityErr != nil || !alive {
		select {
		case err = <-waitErr:
			finished = true
		case <-time.After(100 * time.Millisecond):
			_ = cmd.Process.Kill()
			<-waitErr
			if identityErr == nil {
				identityErr = fmt.Errorf("rsync exited before its identity could be recorded")
			}
			return errors.Join(fmt.Errorf("identify rsync process: %v", identityErr), closeSession())
		}
	} else if _, err := s.Store.Update(id, func(j *store.Job) error {
		j.RsyncPID = cmd.Process.Pid
		j.RsyncStart = rsyncStart
		return nil
	}); err != nil {
		_ = cmd.Process.Kill()
		<-waitErr
		return errors.Join(err, closeSession())
	}
	waitForHop := !finished && !job.Spec.Local && session == nil
	if waitForHop {
		select {
		case <-hop.done:
		case err = <-waitErr:
			finished = true
		}
	}
	if !finished {
		job, _ = s.Store.Get(id)
		message := "rsync started"
		if waitForHop {
			message = "second-hop SSH authenticated"
		}
		if err := s.transition(job, store.Running, message); err != nil {
			_ = cmd.Process.Kill()
			<-waitErr
			return errors.Join(s.stopped(err), closeSession())
		}
		err = <-waitErr
	}
	_ = progressOutput.Flush()
	_ = stderrOutput.Flush()
	if err != nil {
		err = errors.Join(err, closeSession())
	}
	job, getErr := s.Store.Get(id)
	if getErr != nil {
		return getErr
	}
	if job.State == store.Cancelled {
		return nil
	}
	if err == nil {
		if job.Spec.Verify {
			if e := s.transition(job, store.Verifying, "transfer finished; checking SHA-256 manifests"); e != nil {
				return s.stopped(e)
			}
			var summary verify.Summary
			var verifyErr error
			if job.Spec.Local {
				summary, verifyErr = verify.CompareLocal(source, destination, job.Spec.Contents)
			} else if job.Spec.Push {
				summary, verifyErr = verify.ComparePush(ctx, process.OSRunner{}, job.Spec.ManagedConfig, source, destination, job.Spec.Contents, session.Socket)
			} else {
				summary, verifyErr = verify.Compare(ctx, process.OSRunner{}, job.Spec.ManagedConfig, source, destination, job.Spec.Contents, session.Socket)
			}
			job, _ = s.Store.Get(id)
			if job.State == store.Cancelled {
				return nil
			}
			if verifyErr != nil {
				verifyErr = errors.Join(verifyErr, closeSession())
				return s.stopped(s.fail(job, verifyErr, "SHA-256 verification failed"))
			}
			_, e := s.Store.Update(id, func(j *store.Job) error {
				if j.State == store.Verifying {
					j.Verification = &store.Verification{Algorithm: "sha256", Files: summary.Files, Directories: summary.Directories, Symlinks: summary.Symlinks, CheckedAt: time.Now()}
					j.UpdatedAt = time.Now()
				}
				return nil
			})
			if e != nil {
				return e
			}
			if e := closeSession(); e != nil {
				return s.stopped(s.fail(job, e, "verification SSH cleanup failed"))
			}
		}
		job, _ = s.Store.Get(id)
		if job.State == store.Cancelled {
			return nil
		}
		return s.stopped(s.transition(job, store.Completed, "transfer completed"))
	}
	exitCode := 1
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	_, _ = s.Store.Update(id, func(j *store.Job) error {
		if j.State != store.Cancelled {
			j.ExitCode = &exitCode
			j.Error = err.Error()
			j.UpdatedAt = time.Now()
		}
		return nil
	})
	if authenticationFailure(exitCode, string(stderrOutput.diagnostic)) {
		return s.stopped(s.transition(job, store.AuthRequired, "authentication is required before retry"))
	}
	return s.stopped(s.transition(job, store.Failed, fmt.Sprintf("rsync exited with code %d", exitCode)))
}

func (s Service) stopped(err error) error {
	if errors.Is(err, errStopped) {
		return nil
	}
	return err
}

func (s Service) fail(job store.Job, err error, message string) error {
	_, saveErr := s.Store.Update(job.ID, func(j *store.Job) error {
		if j.State != store.Cancelled {
			j.Error = err.Error()
			j.UpdatedAt = time.Now()
		}
		return nil
	})
	if saveErr != nil {
		return saveErr
	}
	state := store.Failed
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && authenticationFailure(exitErr.ExitCode(), err.Error()) {
		state = store.AuthRequired
	}
	return s.transition(job, state, message)
}

func authenticationFailure(exitCode int, diagnostic string) bool {
	if exitCode != 255 {
		return false
	}
	text := strings.ToLower(diagnostic)
	for _, marker := range []string{
		"permission denied (publickey",
		"permission denied (password",
		"authentication failed",
		"too many authentication failures",
		"sign_and_send_pubkey: signing failed",
		"no more authentication methods to try",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func ResolvePaths(spec protocol.TransferSpec) (string, string, error) {
	if spec.SourceRoot == "" || spec.SourcePath == "" || spec.DestinationRoot == "" || spec.DestinationPath == "" {
		return "", "", fmt.Errorf("transfer path metadata is incomplete")
	}
	if spec.Push {
		sourceRoot, err := pathenv.Expand(spec.SourceRoot)
		if err != nil {
			return "", "", fmt.Errorf("source root: %w", err)
		}
		sourcePath, err := pathenv.Join(sourceRoot, spec.SourcePath)
		if err != nil {
			return "", "", fmt.Errorf("source path: %w", err)
		}
		checked := filepath.Dir(sourcePath)
		if spec.Contents {
			checked = sourcePath
		}
		if err := containedIn(sourceRoot, checked); err != nil {
			return "", "", fmt.Errorf("source path: %w", err)
		}
		return sourcePath, spec.Destination, nil
	}
	destinationRoot, err := pathenv.Expand(spec.DestinationRoot)
	if err != nil {
		return "", "", fmt.Errorf("destination root: %w", err)
	}
	destinationPath, err := pathenv.Join(destinationRoot, spec.DestinationPath)
	if err != nil {
		return "", "", fmt.Errorf("destination path: %w", err)
	}
	// The executor's filesystem is checked through symlinks, so a link
	// planted under a shared root cannot redirect the copy outside it. The
	// final source component may itself be a symlink because rsync copies it
	// as a link unless --contents asks to follow it.
	if err := containedIn(destinationRoot, destinationPath); err != nil {
		return "", "", fmt.Errorf("destination path: %w", err)
	}
	if !spec.Local {
		// Cross-node sources are expanded and confined on the source host.
		return spec.Source, destinationPath, nil
	}
	sourceRoot, err := pathenv.Expand(spec.SourceRoot)
	if err != nil {
		return "", "", fmt.Errorf("source root: %w", err)
	}
	sourcePath, err := pathenv.Join(sourceRoot, spec.SourcePath)
	if err != nil {
		return "", "", fmt.Errorf("source path: %w", err)
	}
	checked := filepath.Dir(sourcePath)
	if spec.Contents {
		checked = sourcePath
	}
	if err := containedIn(sourceRoot, checked); err != nil {
		return "", "", fmt.Errorf("source path: %w", err)
	}
	return sourcePath, destinationPath, nil
}

func ValidateLocalPaths(source, destination string) error {
	if !filepath.IsAbs(source) || !filepath.IsAbs(destination) {
		return fmt.Errorf("local source and destination must be absolute paths")
	}
	source, err := canonicalLocalPath(source)
	if err != nil {
		return err
	}
	destination, err = canonicalLocalPath(destination)
	if err != nil {
		return err
	}
	if nestedLocalPath(source, destination) || nestedLocalPath(destination, source) {
		return fmt.Errorf("local source and destination overlap")
	}
	return nil
}

func containedIn(root, value string) error {
	canonicalRoot, err := canonicalLocalPath(root)
	if err != nil {
		return err
	}
	canonical, err := canonicalLocalPath(value)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(canonicalRoot, canonical)
	if err != nil || !filepath.IsLocal(rel) && rel != "." {
		return fmt.Errorf("%s resolves outside location root %s", value, root)
	}
	return nil
}

func canonicalLocalPath(value string) (string, error) {
	value = filepath.Clean(value)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(value)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if _, lstatErr := os.Lstat(value); lstatErr == nil {
			return "", err
		} else if !os.IsNotExist(lstatErr) {
			return "", lstatErr
		}
		parent := filepath.Dir(value)
		if parent == value {
			return "", err
		}
		missing = append(missing, filepath.Base(value))
		value = parent
	}
}

func nestedLocalPath(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func (s Service) transition(job store.Job, to store.State, message string) error {
	from := job.State
	_, err := s.Store.Update(job.ID, func(j *store.Job) error {
		if j.State == store.Cancelled || j.State == store.Interrupted {
			return nil
		}
		from = j.State
		j.State = to
		j.UpdatedAt = time.Now()
		return nil
	})
	if err != nil {
		return err
	}
	if from == store.Cancelled || from == store.Interrupted {
		return errStopped
	}
	return s.Store.AppendEvent(job.ID, store.Event{Time: time.Now(), Type: "state_change", From: from, To: to, Message: message})
}

type hopAuth struct {
	once sync.Once
	done chan struct{}
}

func newHopAuth() *hopAuth {
	return &hopAuth{done: make(chan struct{})}
}

func (h *hopAuth) mark() {
	if h == nil {
		return
	}
	h.once.Do(func() { close(h.done) })
}

func sshAuthenticated(text string) bool {
	return strings.Contains(text, "Authenticated to ") || strings.Contains(strings.ToLower(text), "authentication succeeded")
}

func sshDebugLine(line string) bool {
	return strings.HasPrefix(line, "debug1:") || strings.HasPrefix(line, "debug2:") || strings.HasPrefix(line, "debug3:") || strings.HasPrefix(line, "Authenticated to ") || strings.HasPrefix(line, "OpenSSH_") || strings.HasPrefix(line, "Transferred:") || strings.HasPrefix(line, "Bytes per second:")
}

type logWriter struct {
	store             *store.FileStore
	id, stream        string
	captureDiagnostic bool
	filterSSHDebug    bool
	diagnostic        []byte
	pending           string
	hop               *hopAuth
}

type progressWriter struct {
	store   *store.FileStore
	id      string
	pending string
	hop     *hopAuth
}

func (w *progressWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.hop.mark()
	}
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
	_, _ = w.store.Update(w.id, func(job *store.Job) error {
		if job.State == store.Running {
			job.Progress = &store.Progress{BytesTransferred: parsed.BytesTransferred, TotalBytes: parsed.TotalBytes, Percent: parsed.Percent, UpdatedAt: time.Now()}
			job.UpdatedAt = time.Now()
		}
		return nil
	})
}

func (w *logWriter) Write(p []byte) (int, error) {
	if w.captureDiagnostic && len(w.diagnostic) < 64*1024 {
		remaining := 64*1024 - len(w.diagnostic)
		w.diagnostic = append(w.diagnostic, p[:min(len(p), remaining)]...)
	}
	if sshAuthenticated(string(p)) || sshAuthenticated(string(w.diagnostic)) {
		w.hop.mark()
	}
	if !w.filterSSHDebug {
		if err := w.store.AppendLog(w.id, w.stream, p); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	w.pending += string(p)
	for {
		index := strings.IndexByte(w.pending, '\n')
		if index < 0 {
			break
		}
		line := w.pending[:index+1]
		w.pending = w.pending[index+1:]
		if sshDebugLine(strings.TrimRight(line, "\r\n")) {
			continue
		}
		if err := w.store.AppendLog(w.id, w.stream, []byte(line)); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *logWriter) Flush() error {
	if w == nil || w.pending == "" {
		return nil
	}
	line := w.pending
	w.pending = ""
	if w.filterSSHDebug && sshDebugLine(strings.TrimRight(line, "\r\n")) {
		return nil
	}
	return w.store.AppendLog(w.id, w.stream, []byte(line))
}
