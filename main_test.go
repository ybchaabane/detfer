package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/agent"
	"github.com/ybchaabane/detfer/internal/config"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

func TestConfigPathUsesRouteName(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("DETFER_CONFIG", "")
	current := filepath.Join(root, "detfer/config.toml")
	if got := configPath(); got != current {
		t.Fatalf("config path = %q", got)
	}
	override := filepath.Join(root, "selected.toml")
	t.Setenv("DETFER_CONFIG", override)
	if got := configPath(); got != override {
		t.Fatalf("config override = %q", got)
	}
}

func TestConfigInitWritesStarterFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "detfer", "config.toml")
	if err := writeExampleConfig(path, false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config mode = %o", info.Mode().Perm())
	}
	if _, err := config.Load(path); err != nil {
		t.Fatal(err)
	}
	if err := writeExampleConfig(path, false); err == nil {
		t.Fatal("expected existing config to be kept")
	}
	if err := os.WriteFile(path, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeExampleConfig(path, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != exampleConfig {
		t.Fatal("force did not restore the starter config")
	}
}

func TestConfiguredExecutorsIncludesLocalOnlyNodes(t *testing.T) {
	c := config.Config{Nodes: map[string]model.Node{"source": {Name: "source"}, "local": {Name: "local", Executor: true}, "remote": {Name: "remote", Executor: true, ForwardAgent: true}}}
	names := configuredExecutors(c)
	if len(names) != 2 || names[0] != "local" || names[1] != "remote" {
		t.Fatalf("executors = %v", names)
	}
}

func TestJobStoreRootUsesRouteName(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, ".local/state/detfer/jobs")
	if got := jobStoreRoot(home); got != want {
		t.Fatalf("job store = %q", got)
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

func TestLocalRouteRequiresRemoteCapability(t *testing.T) {
	node := model.Node{Name: "executor"}
	client := agent.Client{Runner: handshakeRunner{}}
	if err := requireCapabilities(context.Background(), client, node, []string{"transfer.local"}); err == nil || !strings.Contains(err.Error(), "rerun setup") {
		t.Fatalf("expected setup guidance for older runtime, got %v", err)
	}
	client.Runner = handshakeRunner{capabilities: []string{"transfer.local"}}
	if err := requireCapabilities(context.Background(), client, node, []string{"transfer.local"}); err != nil {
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
