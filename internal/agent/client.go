package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"remote-xfer/internal/endpoint"
	"remote-xfer/internal/model"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
)

type Client struct {
	Runner        process.Runner
	AgentPath     string
	ProtocolMinor int
}

func (c Client) Call(ctx context.Context, node model.Node, request protocol.Request) (protocol.Response, error) {
	if c.Runner == nil {
		return protocol.Response{}, fmt.Errorf("RPC runner is required")
	}
	if request.ProtocolMajor == 0 {
		request.ProtocolMajor = protocol.Major
	}
	request.ProtocolMinor = c.ProtocolMinor
	data, err := json.Marshal(request)
	if err != nil {
		return protocol.Response{}, err
	}
	command := endpoint.Command(node, c.AgentPath, "agent", "rpc", "--executor", node.Name)
	command.Stdin = append(data, '\n')
	result, err := c.Runner.Run(ctx, command)
	if err != nil {
		return protocol.Response{}, fmt.Errorf("agent RPC: %w", err)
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
