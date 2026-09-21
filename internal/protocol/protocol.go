package protocol

import "encoding/json"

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
