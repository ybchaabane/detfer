package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/agent"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

type logTailRunner struct {
	requests []protocol.LogRead
}

func (r *logTailRunner) Run(_ context.Context, command process.Command) (process.Result, error) {
	var request protocol.Request
	if err := json.Unmarshal(command.Stdin, &request); err != nil {
		return process.Result{}, err
	}
	params, err := json.Marshal(request.Params)
	if err != nil {
		return process.Result{}, err
	}
	var read protocol.LogRead
	if err := json.Unmarshal(params, &read); err != nil {
		return process.Result{}, err
	}
	r.requests = append(r.requests, read)
	chunk := protocol.LogChunk{Data: read.Stream + "-tail\n", Offset: 128, NextOffset: 256, Truncated: true}
	result, err := json.Marshal(chunk)
	if err != nil {
		return process.Result{}, err
	}
	response, err := json.Marshal(protocol.Response{ProtocolMajor: protocol.Major, Result: result})
	if err != nil {
		return process.Result{}, err
	}
	return process.Result{Stdout: append(response, '\n')}, nil
}

func TestRemoteBackendLogsRequestTheTailAndMarkTruncation(t *testing.T) {
	runner := &logTailRunner{}
	backend := RemoteBackend{Client: agent.Client{Runner: runner, AgentPath: "/home/u/.local/bin/detfer"}, Node: model.Node{Name: "gamma", SSH: "gamma"}}
	text, err := backend.Logs(context.Background(), "gamma:one")
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.requests) != 2 || !runner.requests[0].Tail || runner.requests[0].Limit != 64*1024 {
		t.Fatalf("log requests = %+v", runner.requests)
	}
	if !strings.Contains(text, "[stdout, last 64 KiB]") || !strings.Contains(text, "stdout-tail") || !strings.Contains(text, "truncated this log at 10 MiB") {
		t.Fatalf("logs = %q", text)
	}
}
