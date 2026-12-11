package main

import (
	"context"
	"encoding/json"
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
	t.Setenv("ROUTE_XFER_CONFIG", "")
	current := filepath.Join(root, "route-xfer/config.toml")
	if got := configPath(); got != current {
		t.Fatalf("config path = %q", got)
	}
	override := filepath.Join(root, "selected.toml")
	t.Setenv("ROUTE_XFER_CONFIG", override)
	if got := configPath(); got != override {
		t.Fatalf("config override = %q", got)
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
	want := filepath.Join(home, ".local/state/route-xfer/jobs")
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
