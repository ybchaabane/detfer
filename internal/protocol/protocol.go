package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"github.com/ybchaabane/detfer/internal/model"
	"io"
)

const (
	Major           = 1
	Minor           = 2
	PreviewPageSize = 200
	maxLine         = 1 << 20
)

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
	Engine          string   `json:"engine"`
	Source          string   `json:"source"`
	Destination     string   `json:"destination"`
	ManagedConfig   string   `json:"managed_config"`
	DryRun          bool     `json:"dry_run,omitempty"`
	Overwrite       bool     `json:"overwrite,omitempty"`
	Contents        bool     `json:"contents,omitempty"`
	Verify          bool     `json:"verify,omitempty"`
	Local           bool     `json:"local,omitempty"`
	Push            bool     `json:"push,omitempty"`
	SourceRoot      string   `json:"source_root,omitempty"`
	SourcePath      string   `json:"source_path,omitempty"`
	DestinationRoot string   `json:"destination_root,omitempty"`
	DestinationPath string   `json:"destination_path,omitempty"`
	Exclude         []string `json:"exclude,omitempty"`
	BWLimit         string   `json:"bwlimit,omitempty"`
	Compress        bool     `json:"compress,omitempty"`
	Checksum        bool     `json:"checksum,omitempty"`
}

type TransferPreview struct {
	Executor            string          `json:"executor"`
	Source              string          `json:"source"`
	Destination         string          `json:"destination"`
	DestinationExists   bool            `json:"destination_exists"`
	DestinationConflict bool            `json:"destination_conflict"`
	ExitCode            int             `json:"exit_code"`
	Stderr              string          `json:"stderr,omitempty"`
	PreviewID           string          `json:"preview_id,omitempty"`
	ExpiresAt           string          `json:"expires_at,omitempty"`
	Counts              PreviewCounts   `json:"counts"`
	Changes             []PreviewChange `json:"changes"`
	NextOffset          int             `json:"next_offset,omitempty"`
	Complete            bool            `json:"complete"`
	SourceBytes         int64           `json:"source_bytes,omitempty"`
	DestFreeBytes       int64           `json:"dest_free_bytes,omitempty"`
	SpaceKnown          bool            `json:"space_known,omitempty"`
}

type PreviewCounts struct {
	Added    int `json:"added"`
	Updated  int `json:"updated"`
	Metadata int `json:"metadata"`
}

type PreviewChange struct {
	DestinationPath string `json:"destination_path"`
	Action          string `json:"action"`
	Itemize         string `json:"itemize"`
	RawLine         string `json:"raw_line"`
}

type PreviewPageRequest struct {
	PreviewID string `json:"preview_id"`
	Offset    int    `json:"offset"`
	Limit     int    `json:"limit"`
}

type PreviewPage struct {
	Changes    []PreviewChange `json:"changes"`
	NextOffset int             `json:"next_offset,omitempty"`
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
	Tail   bool   `json:"tail,omitempty"`
}
type LogChunk struct {
	Data       string `json:"data"`
	Offset     int64  `json:"offset,omitempty"`
	NextOffset int64  `json:"next_offset"`
	EOF        bool   `json:"eof"`
	Truncated  bool   `json:"truncated,omitempty"`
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
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > maxLine {
			return fmt.Errorf("RPC line exceeds %d bytes", maxLine)
		}
		line = append(line, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return err
		}
		return json.Unmarshal(line, value)
	}
}
