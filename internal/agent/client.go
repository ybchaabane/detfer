package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ybchaabane/detfer/internal/endpoint"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

type Client struct {
	Runner    process.Runner
	AgentPath string
	Mux       *endpoint.Mux
}

func (c Client) Call(ctx context.Context, node model.Node, request protocol.Request) (protocol.Response, error) {
	if c.Runner == nil {
		return protocol.Response{}, fmt.Errorf("RPC runner is required")
	}
	if request.ProtocolMajor == 0 {
		request.ProtocolMajor = protocol.Major
	}
	request.ProtocolMinor = protocol.Minor
	data, err := json.Marshal(request)
	if err != nil {
		return protocol.Response{}, err
	}
	if !NeedsAgent(request.Method) {
		node.ForwardAgent = false
	}
	muxed := c.Mux != nil && !node.ForwardAgent
	command := endpoint.Command(node, c.AgentPath, "agent", "rpc", "--executor", node.Name)
	if muxed {
		command = endpoint.MuxCommand(c.Mux, node, c.AgentPath, "agent", "rpc", "--executor", node.Name)
	}
	command.Stdin = append(data, '\n')
	result, err := c.Runner.Run(ctx, command)
	if err != nil && muxed {
		// A dead master must not stay on disk for the next poll to hop through.
		c.Mux.Reset()
		command = endpoint.MuxCommand(c.Mux, node, c.AgentPath, "agent", "rpc", "--executor", node.Name)
		command.Stdin = append(data, '\n')
		result, err = c.Runner.Run(ctx, command)
	}
	if err != nil {
		return protocol.Response{}, fmt.Errorf("agent RPC to executor %q: %w", node.Name, err)
	}
	var response protocol.Response
	if err := json.Unmarshal(result.Stdout, &response); err != nil {
		return protocol.Response{}, fmt.Errorf("decode agent RPC response: %w", err)
	}
	if response.Error != "" {
		return response, fmt.Errorf("remote agent: %s", response.Error)
	}
	return response, nil
}

// NeedsAgent reports whether an RPC method can open a second SSH hop from the
// executor. Only these calls forward the controller's agent, so status polling
// and log reads do not expose it on the executor for the whole transfer.
func NeedsAgent(method string) bool {
	switch method {
	case "transfer.preview", "job.submit", "job.retry":
		return true
	}
	return false
}
