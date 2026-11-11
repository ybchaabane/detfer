package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"remote-xfer/internal/agent"
	"remote-xfer/internal/model"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
)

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
