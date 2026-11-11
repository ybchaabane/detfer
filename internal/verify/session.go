package verify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remote-xfer/internal/process"
)

// Session keeps an authenticated second-hop SSH master available after the
// controller's forwarded agent disconnects. It is used only by verified jobs.
type Session struct {
	Config string
	Alias  string
	Socket string
	dir    string
	runner process.Runner
}

func OpenSession(ctx context.Context, runner process.Runner, managedConfig, source string) (*Session, error) {
	colon := strings.IndexByte(source, ':')
	if colon <= 0 || runner == nil {
		return nil, fmt.Errorf("verification needs a remote source and command runner")
	}
	dir, err := os.MkdirTemp("", "remote-xfer-verify-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "ssh.sock")
	stdout, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	defer stdout.Close()
	logPath := filepath.Join(dir, "startup.log")
	stderr, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	defer stderr.Close()
	command := process.Command{Program: "ssh", Args: []string{
		"-T", "-F", managedConfig, "-o", "BatchMode=yes", "-M", "-S", socket,
		"-o", "ControlPersist=120", "-f", "-N", source[:colon],
	}, StdoutFile: stdout, StderrFile: stderr}
	result, err := runner.Run(ctx, command)
	if err != nil {
		logData, _ := os.ReadFile(logPath)
		_ = os.RemoveAll(dir)
		message := strings.TrimSpace(string(logData) + string(result.Stderr))
		return nil, fmt.Errorf("establish verification SSH session: %w: %s", err, message)
	}
	return &Session{Config: managedConfig, Alias: source[:colon], Socket: socket, dir: dir, runner: runner}, nil
}

func (s *Session) Close() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.runner.Run(ctx, process.Command{Program: "ssh", Args: []string{
		"-T", "-F", s.Config, "-S", s.Socket, "-O", "exit", s.Alias,
	}})
	_ = os.RemoveAll(s.dir)
}
