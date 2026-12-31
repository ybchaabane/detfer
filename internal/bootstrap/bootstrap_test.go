package bootstrap

import (
	"context"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recordingRunner struct{ calls []process.Command }

func (r *recordingRunner) Run(_ context.Context, c process.Command) (process.Result, error) {
	r.calls = append(r.calls, c)
	if c.Program == "ssh" && len(c.Args) > 3 && c.Args[len(c.Args)-1] == "-s" {
		return process.Result{Stdout: []byte("Linux\n")}, nil
	}
	if c.Program == "ssh" && len(c.Args) > 3 && c.Args[len(c.Args)-1] == "-m" {
		return process.Result{Stdout: []byte("x86_64\n")}, nil
	}
	if c.Program == "ssh" && len(c.Args) > 3 && c.Args[len(c.Args)-1] == "$HOME" {
		return process.Result{Stdout: []byte("/home/test\n")}, nil
	}
	if c.Program == "ssh" {
		return process.Result{}, nil
	}
	return process.Result{}, nil
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("/tmp/a'b"); got != "'/tmp/a'\\''b'" {
		t.Fatalf("quote = %q", got)
	}
}
func TestSetupRejectsUnsafeExecutor(t *testing.T) {
	err := (Service{Runner: &recordingRunner{}, Version: "0.1.0", Binary: "dist/detfer"}).Setup(context.Background(), model.Node{SSH: "bad;host"}, nil)
	if err == nil {
		t.Fatal("expected unsafe alias error")
	}
}

func TestSetupValidatesInstalledRuntime(t *testing.T) {
	runner := &recordingRunner{}
	binary := filepath.Join(t.TempDir(), "detfer")
	if err := os.WriteFile(binary, []byte("\x7fELFtest executable"), 0700); err != nil {
		t.Fatal(err)
	}
	err := (Service{Runner: runner, Version: "0.1.0", Binary: binary}).Setup(context.Background(), model.Node{SSH: "gamma"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) < 10 {
		t.Fatalf("expected provisioning and validation calls, got %d", len(runner.calls))
	}
	locked := false
	for _, call := range runner.calls {
		if strings.Contains(strings.Join(call.Args, " "), "ssh-add") || strings.Contains(strings.Join(call.Args, " "), "$SSH_AUTH_SOCK") {
			t.Fatalf("local-only setup checked a forwarded agent: %#v", call)
		}
		if call.Program == "ssh" && strings.Contains(strings.Join(call.Args, " "), "flock -x") && strings.Contains(strings.Join(call.Args, " "), "/versions/.install.lock") {
			locked = true
		}
	}
	if !locked {
		t.Fatal("runtime activation was not protected by the install lock")
	}
}

func TestSetupCreatesPrivateToolDirectories(t *testing.T) {
	runner := &recordingRunner{}
	binary := filepath.Join(t.TempDir(), "detfer")
	if err := os.WriteFile(binary, []byte("\x7fELFtest executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := (Service{Runner: runner, Version: "0.1.0", Binary: binary}).Setup(context.Background(), model.Node{SSH: "gamma"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, call := range runner.calls {
		joined := strings.Join(call.Args, " ")
		if strings.Contains(joined, "chmod 700") && strings.Contains(joined, "'--private' '/home/test/.local/libexec/detfer'") && strings.Contains(joined, "'--check'") && strings.Contains(joined, "'/home/test/.local'") {
			return
		}
		if strings.Contains(joined, "mkdir -p /home") {
			t.Fatalf("runtime directory created without permission checks: %s", joined)
		}
	}
	t.Fatal("setup did not create private runtime directories")
}

func TestSetupRejectsNonLinuxRuntime(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "detfer")
	if err := os.WriteFile(binary, []byte("mach-o"), 0700); err != nil {
		t.Fatal(err)
	}
	err := (Service{Runner: &recordingRunner{}, Version: "0.1.0", Binary: binary}).Setup(context.Background(), model.Node{SSH: "gamma"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Linux executable") {
		t.Fatalf("setup error = %v", err)
	}
}

func TestDoctorRejectsOptionLikeAlias(t *testing.T) {
	failures := (Service{Runner: &recordingRunner{}}).Doctor(context.Background(), model.Node{SSH: "-oProxyCommand=x"}, nil)
	if len(failures) != 1 || !strings.Contains(failures[0].Error(), "unsafe") {
		t.Fatalf("failures = %v", failures)
	}
}

type locationRunner struct {
	recordingRunner
	failWrite bool
}

func (r *locationRunner) Run(ctx context.Context, c process.Command) (process.Result, error) {
	if r.failWrite && strings.Contains(strings.Join(c.Args, " "), "write") {
		return process.Result{Stderr: []byte("location root /project is not writable")}, os.ErrPermission
	}
	return r.recordingRunner.Run(ctx, c)
}

func TestCheckLocationsRequiresWritableExecutorRoots(t *testing.T) {
	runner := &locationRunner{failWrite: true}
	failures := (Service{Runner: runner}).CheckLocations(context.Background(), model.Node{Name: "gamma", SSH: "gamma"}, nil, []model.Location{{Name: "project", Node: "gamma", Root: "/project"}})
	if len(failures) != 1 || !strings.Contains(failures[0].Error(), "location project") || !strings.Contains(failures[0].Error(), "not writable") {
		t.Fatalf("failures = %v", failures)
	}
	runner.failWrite = false
	failures = (Service{Runner: runner}).CheckLocations(context.Background(), model.Node{Name: "gamma", SSH: "gamma"}, nil, []model.Location{{Name: "project", Node: "gamma", Root: "/project"}, {Name: "other", Node: "alpha", Root: "/data"}})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures = %v", failures)
	}
}

func TestCheckLocationsQuotesHopRootChecks(t *testing.T) {
	runner := &recordingRunner{}
	failures := (Service{Runner: runner}).CheckLocations(context.Background(), model.Node{Name: "gamma", SSH: "gamma"}, []Target{{Node: model.Node{Name: "alpha"}}}, []model.Location{{Name: "data", Node: "alpha", Root: "$HOME/data"}})
	if len(failures) != 0 {
		t.Fatalf("failures = %v", failures)
	}
	var hop string
	for _, call := range runner.calls {
		joined := strings.Join(call.Args, " ")
		if strings.Contains(joined, "alpha") && strings.Contains(joined, "$HOME/data") {
			hop = joined
		}
	}
	if hop == "" || !strings.Contains(hop, "sh -c") {
		t.Fatalf("hop check was not quoted through the executor: %q", hop)
	}
}
