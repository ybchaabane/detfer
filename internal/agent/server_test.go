package agent

import (
	"bytes"
	"encoding/json"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
	"strings"
	"syscall"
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

func TestSubmitCreatesPersistedJob(t *testing.T) {
	server := Server{Store: store.New(t.TempDir()), Executor: "gamma"}
	response := server.handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Executor: "gamma", Spec: protocol.TransferSpec{Engine: "rsync", Source: "alpha:/data/a b", Destination: "/project/a b", ManagedConfig: "/home/u/.config/ssh-xfer/ssh/config"}}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.PID == 0 {
		t.Fatalf("unexpected job: %+v", job)
	}
	_ = syscall.Kill(-job.PID, syscall.SIGTERM)
}

func TestSubmitRejectsUnsafeManagedConfig(t *testing.T) {
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Spec: protocol.TransferSpec{Engine: "rsync", Source: "a", Destination: "b", ManagedConfig: "/tmp/x;touch /tmp/pwned"}}})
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
