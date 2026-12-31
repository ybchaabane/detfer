package endpoint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
)

// Mux is a TUI-only SSH master. The control socket lives in a directory owned
// by this process and is removed when the TUI exits. A later process never
// reuses that path, so a leftover socket from a broken tunnel cannot be hopped
// through.
type Mux struct {
	Dir    string
	Path   string
	Runner process.Runner

	mu    sync.Mutex
	hosts map[string]string
}

func StartMux() (*Mux, error) {
	dir, err := os.MkdirTemp(muxTempDir(), "detfer-tui-")
	if err != nil {
		return nil, fmt.Errorf("create TUI SSH control directory: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &Mux{Dir: dir, Path: filepath.Join(dir, "%C"), Runner: process.OSRunner{}, hosts: map[string]string{}}, nil
}

func muxTempDir() string {
	dir := os.TempDir()
	if len(filepath.Join(dir, "detfer-tui-", "0123456789abcdef0123456789abcdef01234567")) < 100 {
		return dir
	}
	return "/tmp"
}

func MuxCommand(mux *Mux, node model.Node, remoteArgs ...string) process.Command {
	if mux == nil || node.ForwardAgent {
		return Command(node, remoteArgs...)
	}
	mux.remember(node)
	args := []string{
		"-T", "-o", "BatchMode=yes",
		"-o", "ControlMaster=auto",
		"-o", "ControlPath=" + mux.Path,
		"-o", "ControlPersist=no",
		node.SSH,
	}
	args = append(args, remoteArgs...)
	return process.Command{Program: "ssh", Args: args}
}

func (m *Mux) remember(node model.Node) {
	if m == nil || node.SSH == "" {
		return
	}
	m.mu.Lock()
	m.hosts[node.SSH] = node.SSH
	m.mu.Unlock()
}

// Reset drops every master owned by this TUI process. The directory stays in
// place so the next poll can open a fresh master.
func (m *Mux) Reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	hosts := make([]string, 0, len(m.hosts))
	for host := range m.hosts {
		hosts = append(hosts, host)
	}
	m.mu.Unlock()
	runner := m.Runner
	if runner == nil {
		runner = process.OSRunner{}
	}
	for _, host := range hosts {
		_, _ = runner.Run(context.Background(), process.Command{
			Program: "ssh",
			Args:    []string{"-O", "exit", "-o", "ControlPath=" + m.Path, host},
		})
	}
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.Remove(filepath.Join(m.Dir, entry.Name()))
	}
}

func (m *Mux) Close() {
	if m == nil {
		return
	}
	m.Reset()
	_ = os.RemoveAll(m.Dir)
}
