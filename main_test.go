package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/agent"
	"github.com/ybchaabane/detfer/internal/config"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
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

func TestConfigPathUsesHomeConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("DETFER_CONFIG", "")
	want := filepath.Join(home, ".config", "detfer", "config.toml")
	if got := configPath(); got != want {
		t.Fatalf("config path = %q, want %q", got, want)
	}
}

func TestConfigPathRejectsRelativeXDGConfigHome(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "relative-config")
	t.Setenv("DETFER_CONFIG", "")
	if got := configPath(); got != "config.toml" {
		t.Fatalf("config path = %q", got)
	}
}

func TestLegacyDarwinConfigPathIsUnusedOffDarwin(t *testing.T) {
	if _, err := legacyDarwinConfigPath(); err == nil {
		t.Fatal("expected legacy Darwin config path to be unused")
	}
}

func TestConfigPathPrefersExistingDefaultOverLegacy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("DETFER_CONFIG", "")
	current := filepath.Join(home, ".config", "detfer", "config.toml")
	if err := os.MkdirAll(filepath.Dir(current), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(current, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, "Library", "Application Support", "detfer", "config.toml")
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(""), 0600); err != nil {
		t.Fatal(err)
	}
	if got := configPath(); got != current {
		t.Fatalf("config path = %q, want %q", got, current)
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

func TestTargetOrderAddsProxyJumpHops(t *testing.T) {
	c := config.Config{Nodes: map[string]model.Node{
		"gamma": {Name: "gamma", SSH: "gamma"},
		"alpha": {Name: "alpha", SSH: "alpha", ProxyJump: "jump"},
		"jump":  {Name: "jump", SSH: "jump"},
	}}
	order, listed, err := targetOrder(c, "gamma,alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 || order[0] != "gamma" || order[1] != "alpha" || order[2] != "jump" {
		t.Fatalf("order = %v", order)
	}
	if !listed["gamma"] || !listed["alpha"] || listed["jump"] {
		t.Fatalf("listed = %v", listed)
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

func TestFollowStreamsDefaultsToBoth(t *testing.T) {
	got, err := followStreams("both")
	if err != nil || len(got) != 2 || got[0] != "stdout" || got[1] != "stderr" {
		t.Fatalf("both = %v, %v", got, err)
	}
	got, err = followStreams("stderr")
	if err != nil || len(got) != 1 || got[0] != "stderr" {
		t.Fatalf("stderr = %v, %v", got, err)
	}
	if _, err := followStreams("events"); err == nil {
		t.Fatal("expected invalid stream to fail")
	}
}

func TestOrdinarySubmitRequiresJobSubmitCapability(t *testing.T) {
	got := transferCapabilities(protocol.TransferSpec{})
	if len(got) != 1 || got[0] != "job.submit" {
		t.Fatalf("ordinary submit capabilities = %v", got)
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

func TestFormatJobLineIncludesProgressAndError(t *testing.T) {
	job := store.Job{
		ID: "gamma:1", State: store.Running, Executor: "gamma",
		Route: model.Route{
			Source:      model.LocationRef{Location: "alpha-work", Path: "run42"},
			Destination: model.LocationRef{Location: "gamma-project", Path: "run42"},
		},
		Progress:  &store.Progress{Percent: 42.4, BytesTransferred: 100},
		UpdatedAt: time.Date(2026, 12, 31, 15, 4, 0, 0, time.Local),
	}
	got := formatJobLine(job)
	for _, want := range []string{"gamma:1", "RUNNING", "gamma", "alpha-work:run42", "gamma-project:run42", "42%", "2026-12-31 15:04"} {
		if !strings.Contains(got, want) {
			t.Fatalf("job line %q missing %q", got, want)
		}
	}
	job.State = store.Failed
	job.Progress = nil
	job.Error = "rsync failed"
	got = formatJobLine(job)
	if !strings.Contains(got, "rsync failed") {
		t.Fatalf("failed job line = %q", got)
	}
}

type jobGetRunner struct{ job store.Job }

func (r jobGetRunner) Run(_ context.Context, command process.Command) (process.Result, error) {
	var request protocol.Request
	if err := json.Unmarshal(command.Stdin, &request); err != nil {
		return process.Result{}, err
	}
	if request.Method != "job.get" {
		return process.Result{}, fmt.Errorf("unexpected RPC method %s", request.Method)
	}
	result, _ := json.Marshal(r.job)
	response, _ := json.Marshal(protocol.Response{Result: result})
	return process.Result{Stdout: response}, nil
}

func TestWaitTimeoutLeavesARunningJob(t *testing.T) {
	job := store.Job{ID: "gamma:one", State: store.Running}
	client := agent.Client{Runner: jobGetRunner{job: job}}
	got, timedOut := waitJob(client, model.Node{Name: "gamma"}, store.Job{ID: job.ID}, false, 20*time.Millisecond)
	if !timedOut || got.State != store.Running {
		t.Fatalf("wait = %+v timedOut=%t", got, timedOut)
	}
}

func TestLocalOnlySkipsLocalAgentCheck(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	if err := requireLocalAgent(true); err != nil {
		t.Fatal(err)
	}
	if err := requireLocalAgent(false); err == nil {
		t.Fatal("cross-node setup should still require a local SSH agent")
	}
}

func TestRootedPathRejectsTraversal(t *testing.T) {
	if _, err := rootedPath("/project/data", "run/../.. /escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := rootedPath("/project/data", "../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	got, err := rootedPath("/project/data", "run42")
	if err != nil || got != "/project/data/run42" {
		t.Fatalf("rooted path = %q, %v", got, err)
	}
}

func TestFlagsFirstKeepsValuesWithCommands(t *testing.T) {
	got := flagsFirst([]string{"JOB", "--timeout", "2s", "--stream", "stderr"}, "--timeout", "--stream")
	want := []string{"--timeout", "2s", "--stream", "stderr", "JOB"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("flagsFirst = %v", got)
	}
}

func TestTerminalStates(t *testing.T) {
	for _, state := range []store.State{store.Completed, store.AuthRequired, store.Failed, store.Cancelled, store.Interrupted} {
		if !terminal(state) {
			t.Fatalf("%s should be terminal", state)
		}
	}
	for _, state := range []store.State{store.Submitted, store.Authenticating, store.Running, store.Verifying} {
		if terminal(state) {
			t.Fatalf("%s should still be running", state)
		}
	}
}

func TestTransferCapabilitiesIncludeSelectedFlags(t *testing.T) {
	got := transferCapabilities(protocol.TransferSpec{Verify: true, Compress: true, Exclude: []string{"tmp"}, Local: true})
	want := []string{"job.submit", "transfer.local", "transfer.verify.sha256", "transfer.rsync.flags"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("capabilities = %v", got)
	}
	got = transferCapabilities(protocol.TransferSpec{Push: true, Verify: true})
	want = []string{"job.submit", "transfer.push", "transfer.verify.sha256"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("capabilities = %v", got)
	}
}
