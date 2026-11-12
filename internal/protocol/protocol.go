package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"route-xfer/internal/model"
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
	Engine          string `json:"engine"`
	Source          string `json:"source"`
	Destination     string `json:"destination"`
	ManagedConfig   string `json:"managed_config"`
	DryRun          bool   `json:"dry_run,omitempty"`
	Overwrite       bool   `json:"overwrite,omitempty"`
	Contents        bool   `json:"contents,omitempty"`
	Verify          bool   `json:"verify,omitempty"`
	Local           bool   `json:"local,omitempty"`
	SourceRoot      string `json:"source_root,omitempty"`
	SourcePath      string `json:"source_path,omitempty"`
	DestinationRoot string `json:"destination_root,omitempty"`
	DestinationPath string `json:"destination_path,omitempty"`
}

type TransferPreview struct {
	Source              string `json:"source"`
	Destination         string `json:"destination"`
	DestinationExists   bool   `json:"destination_exists"`
	DestinationConflict bool   `json:"destination_conflict"`
	ExitCode            int    `json:"exit_code"`
	Stdout              string `json:"stdout,omitempty"`
	Stderr              string `json:"stderr,omitempty"`
}

type TransferResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
}

type JobSubmit struct {
	Executor      string       `json:"executor"`
	Route         model.Route  `json:"route"`
	Spec          TransferSpec `json:"spec"`
	WorkerVersion string       `json:"worker_version"`
}

type TransferPreviewRequest struct {
	Executor string       `json:"executor"`
	Route    model.Route  `json:"route"`
	Spec     TransferSpec `json:"spec"`
}

type LogRead struct {
	JobID  string `json:"job_id"`
	Stream string `json:"stream"`
	Offset int64  `json:"offset"`
	Limit  int    `json:"limit"`
}
type LogChunk struct {
	Data       string `json:"data"`
	NextOffset int64  `json:"next_offset"`
	EOF        bool   `json:"eof"`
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
