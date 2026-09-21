package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"remote-xfer/internal/engine/rsync"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
)

type Server struct {
	Version       string
	ProtocolMinor int
	Runner        process.Runner
}

func (s Server) Serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	for {
		var request protocol.Request
		err := protocol.Read(reader, &request)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		response := s.handle(request)
		if err := protocol.Write(out, response); err != nil {
			return err
		}
	}
}

func (s Server) handle(request protocol.Request) protocol.Response {
	response := protocol.Response{ProtocolMajor: protocol.Major, ProtocolMinor: s.ProtocolMinor, RequestID: request.RequestID}
	if request.ProtocolMajor != protocol.Major {
		response.Error = fmt.Sprintf("protocol major mismatch: local=%d remote=%d", protocol.Major, request.ProtocolMajor)
		return response
	}
	switch request.Method {
	case "protocol.handshake":
		return result(response, protocol.Handshake{Version: s.Version, ProtocolMajor: protocol.Major, ProtocolMinor: s.ProtocolMinor, Capabilities: []string{"protocol.handshake", "endpoint.probe", "job.submit"}})
	case "endpoint.probe":
		return result(response, map[string]any{"ready": true})
	case "job.submit":
		return s.submit(response, request.Params)
	default:
		response.Error = fmt.Sprintf("unsupported RPC method %q", request.Method)
		return response
	}
}

func (s Server) submit(response protocol.Response, params any) protocol.Response {
	data, err := json.Marshal(params)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	var spec protocol.TransferSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		response.Error = fmt.Sprintf("invalid job.submit params: %v", err)
		return response
	}
	if spec.Engine != "rsync" || spec.Source == "" || spec.Destination == "" || !safeConfigPath(spec.ManagedConfig) {
		response.Error = "job.submit requires rsync source, destination, and managed_config"
		return response
	}
	runner := s.Runner
	if runner == nil {
		runner = process.OSRunner{}
	}
	transfer, err := runner.Run(context.Background(), rsync.RemotePull(spec.ManagedConfig, spec.Source, spec.Destination))
	if err != nil && transfer.Code == 0 {
		transfer.Code = 1
	}
	return result(response, protocol.TransferResult{ExitCode: transfer.Code, Stdout: string(transfer.Stdout), Stderr: string(transfer.Stderr)})
}

func safeConfigPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.ContainsAny(path, " \t\r\n;|&$`'\"")
}

func result(response protocol.Response, value any) protocol.Response {
	b, err := json.Marshal(value)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	response.Result = b
	return response
}
