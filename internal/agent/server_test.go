package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
	"strings"
	"testing"
)

func TestServeHandshake(t *testing.T) {
	request := `{"protocol_major":1,"protocol_minor":0,"request_id":"1","method":"protocol.handshake","params":{}}` + "\n"
	var out bytes.Buffer
	if err := (Server{Version: "0.1.0"}).Serve(strings.NewReader(request), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"protocol_major":1`) || !strings.Contains(out.String(), `"version":"0.1.0"`) {
		t.Fatalf("unexpected response: %s", out.String())
	}
}

type transferRunner struct{ command process.Command }

func (r *transferRunner) Run(_ context.Context, command process.Command) (process.Result, error) {
	r.command = command
	return process.Result{}, nil
}

func TestSubmitBuildsRsyncWithoutShellPaths(t *testing.T) {
	runner := &transferRunner{}
	response := (Server{Runner: runner}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.TransferSpec{Engine: "rsync", Source: "alpha:/data/a b", Destination: "/project/a b", ManagedConfig: "/home/u/.config/ssh-xfer/ssh/config"}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	if runner.command.Program != "rsync" || runner.command.Args[len(runner.command.Args)-2] != "alpha:/data/a b" {
		t.Fatalf("unexpected command: %#v", runner.command)
	}
}

func TestSubmitRejectsUnsafeManagedConfig(t *testing.T) {
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.TransferSpec{Engine: "rsync", Source: "a", Destination: "b", ManagedConfig: "/tmp/x;touch /tmp/pwned"}})
	if response.Error == "" {
		t.Fatal("expected unsafe config rejection")
	}
}
func TestServeRejectsUnsupportedMethod(t *testing.T) {
	request := protocol.Request{ProtocolMajor: 1, Method: "exec"}
	var out bytes.Buffer
	b, _ := json.Marshal(request)
	if err := (Server{}).Serve(bytes.NewReader(append(b, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "unsupported RPC method") {
		t.Fatalf("unexpected response: %s", out.String())
	}
}
