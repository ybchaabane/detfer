package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"

	"remote-xfer/internal/protocol"
)

type Server struct {
	Version       string
	ProtocolMinor int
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
		return result(response, protocol.Handshake{Version: s.Version, ProtocolMajor: protocol.Major, ProtocolMinor: s.ProtocolMinor, Capabilities: []string{"protocol.handshake", "endpoint.probe"}})
	case "endpoint.probe":
		return result(response, map[string]any{"ready": true})
	default:
		response.Error = fmt.Sprintf("unsupported RPC method %q", request.Method)
		return response
	}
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
