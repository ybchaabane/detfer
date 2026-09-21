package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

const Major = 1

type Request struct {
	ProtocolMajor int    `json:"protocol_major"`
	ProtocolMinor int    `json:"protocol_minor"`
	RequestID     string `json:"request_id"`
	Method        string `json:"method"`
	Params        any    `json:"params"`
}
type Response struct {
	ProtocolMajor int             `json:"protocol_major"`
	ProtocolMinor int             `json:"protocol_minor"`
	RequestID     string          `json:"request_id"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
}

type Handshake struct {
	Version       string   `json:"version"`
	ProtocolMajor int      `json:"protocol_major"`
	ProtocolMinor int      `json:"protocol_minor"`
	Capabilities  []string `json:"capabilities"`
}

type TransferSpec struct {
	Engine        string `json:"engine"`
	Source        string `json:"source"`
	Destination   string `json:"destination"`
	ManagedConfig string `json:"managed_config"`
}

type TransferResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
}

func Write(w io.Writer, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}
func Read(r *bufio.Reader, value any) error {
	line, err := r.ReadBytes('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(line, value)
}
