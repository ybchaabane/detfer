package endpoint

import (
	"context"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
	"testing"
)

type fakeRunner struct {
	calls  []process.Command
	result process.Result
	err    error
}

func (f *fakeRunner) Run(_ context.Context, c process.Command) (process.Result, error) {
	f.calls = append(f.calls, c)
	return f.result, f.err
}

func TestResolveSSHConfig(t *testing.T) {
	f := &fakeRunner{result: process.Result{Stdout: []byte("hostname login.example\nuser u123\nport 2222\nidentityfile /home/u/.ssh/id.pub\n")}}
	got, err := Resolve(context.Background(), f, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if got.HostName != "login.example" || got.User != "u123" || got.Port != "2222" || got.Identity == "" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestCommandScopesForwarding(t *testing.T) {
	got := Command(model.Node{SSH: "gamma", ForwardAgent: true}, "uname", "-s")
	for i, want := range []string{"-T", "-o", "BatchMode=yes", "-o", "ForwardAgent=yes", "-o", "ControlPath=none", "gamma", "uname", "-s"} {
		if got.Args[i] != want {
			t.Fatalf("arg %d = %q, want %q", i, got.Args[i], want)
		}
	}
}
