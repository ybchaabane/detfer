package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remote-xfer/internal/agent"
	"remote-xfer/internal/model"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
)

func TestConfigPathPrefersRenamedNameAndKeepsLegacyFallback(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("REMOTE_XFER_CONFIG", "")
	t.Setenv("SSH_XFER_CONFIG", "")
	current := filepath.Join(root, "remote-xfer/config.toml")
	legacy := filepath.Join(root, "ssh-xfer/config.toml")
	if got := configPath(); got != current {
		t.Fatalf("fresh config path = %q", got)
	}
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := configPath(); got != legacy {
		t.Fatalf("legacy config path = %q", got)
	}
	t.Setenv("REMOTE_XFER_CONFIG", current)
	if got := configPath(); got != current {
		t.Fatalf("explicit config path = %q", got)
	}
}

func TestJobStoreRootKeepsExistingJobs(t *testing.T) {
	home := t.TempDir()
	current := filepath.Join(home, ".local/state/remote-xfer/jobs")
	legacy := filepath.Join(home, ".local/state/ssh-xfer/jobs")
	if got := jobStoreRoot(home); got != current {
		t.Fatalf("fresh job store = %q", got)
	}
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if got := jobStoreRoot(home); got != legacy {
		t.Fatalf("legacy job store = %q", got)
	}
	if err := os.MkdirAll(current, 0700); err != nil {
		t.Fatal(err)
	}
	if got := jobStoreRoot(home); got != current {
		t.Fatalf("current job store = %q", got)
	}
}

type handshakeRunner struct{ capabilities []string }

func (r handshakeRunner) Run(_ context.Context, command process.Command) (process.Result, error) {
	var request protocol.Request
	if err := json.Unmarshal(command.Stdin, &request); err != nil {
		return process.Result{}, err
	}
	if request.Method != "protocol.handshake" {
		panic("unexpected RPC method")
	}
	result, _ := json.Marshal(protocol.Handshake{Capabilities: r.capabilities})
	response, _ := json.Marshal(protocol.Response{Result: result})
	return process.Result{Stdout: response}, nil
}

func TestVerificationRequiresRemoteCapability(t *testing.T) {
	node := model.Node{Name: "executor"}
	client := agent.Client{Runner: handshakeRunner{}}
	if err := requireVerificationCapability(context.Background(), client, node); err == nil || !strings.Contains(err.Error(), "rerun setup") {
		t.Fatalf("expected setup guidance for older runtime, got %v", err)
	}
	client.Runner = handshakeRunner{capabilities: []string{"transfer.verify.sha256"}}
	if err := requireVerificationCapability(context.Background(), client, node); err != nil {
		t.Fatal(err)
	}
}

func TestRootedPathRejectsTraversal(t *testing.T) {
	if _, err := rootedPath("/project/data", "run/../.. /escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := rootedPath("/project/data", "../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
}
