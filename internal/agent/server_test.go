package agent

import (
	"bytes"
	"encoding/json"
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
