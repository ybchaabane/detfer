package verify

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ybchaabane/detfer/internal/process"
)

// Session owns a foreground SSH master. Closing it waits for the child to exit.
type Session struct {
	Socket string
	dir    string
	cmd    *exec.Cmd
	done   chan error
	PID    int
	Start  string
}

func (s *Session) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

func OpenSession(ctx context.Context, managedConfig, source string) (*Session, error) {
	colon := strings.IndexByte(source, ':')
	if colon <= 0 {
		return nil, fmt.Errorf("verification needs a remote source")
	}
	dir, err := os.MkdirTemp("", "detfer-verify-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "ssh.sock")
	log, err := os.OpenFile(filepath.Join(dir, "startup.log"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "ssh", "-T", "-F", managedConfig, "-o", "BatchMode=yes", "-M", "-S", socket, "-N", source[:colon])
	process.DetachOnParentDeath(cmd)
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		log.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	start, alive, identityErr := process.Identity(cmd.Process.Pid)
	if identityErr != nil || !alive {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = log.Close()
		_ = os.RemoveAll(dir)
		if identityErr == nil {
			identityErr = fmt.Errorf("SSH exited before its identity could be recorded")
		}
		return nil, fmt.Errorf("identify verification SSH process: %v", identityErr)
	}
	_ = log.Close()
	s := &Session{Socket: socket, dir: dir, cmd: cmd, done: make(chan error, 1), PID: cmd.Process.Pid, Start: start}
	go func() { s.done <- cmd.Wait() }()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-s.done:
			logData, _ := os.ReadFile(filepath.Join(dir, "startup.log"))
			os.RemoveAll(dir)
			if err == nil {
				return nil, fmt.Errorf("verification SSH session exited before opening its control socket: %s", strings.TrimSpace(string(logData)))
			}
			return nil, fmt.Errorf("establish verification SSH session: %w: %s", err, strings.TrimSpace(string(logData)))
		case <-deadline.C:
			logData, _ := os.ReadFile(filepath.Join(dir, "startup.log"))
			_ = s.Close()
			detail := strings.TrimSpace(string(logData))
			if detail == "" {
				return nil, fmt.Errorf("verification SSH session did not become ready")
			}
			return nil, fmt.Errorf("verification SSH session did not become ready: %s", detail)
		case <-ctx.Done():
			_ = s.Close()
			return nil, ctx.Err()
		case <-tick.C:
			if _, err := os.Stat(socket); err == nil {
				return s, nil
			}
		}
	}
}

func (s *Session) Close() error {
	if s == nil {
		return nil
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
		_ = os.RemoveAll(s.dir)
		return nil
	case <-time.After(3 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
		_ = os.RemoveAll(s.dir)
		return fmt.Errorf("verification SSH session required a kill")
	}
}
