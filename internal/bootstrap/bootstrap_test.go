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
	err := (Service{Runner: &recordingRunner{}, Version: "0.1.0", Binary: "dist/route-xfer"}).Setup(context.Background(), model.Node{SSH: "bad;host"}, nil)
	if err == nil {
		t.Fatal("expected unsafe alias error")
	}
}

func TestSetupValidatesInstalledRuntime(t *testing.T) {
	runner := &recordingRunner{}
	binary := filepath.Join(t.TempDir(), "route-xfer")
	if err := os.WriteFile(binary, []byte("test executable"), 0700); err != nil {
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
