package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ybchaabane/detfer/internal/agent"
	"github.com/ybchaabane/detfer/internal/jobview"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
)

type Backend interface {
	List(context.Context) ([]store.Job, error)
	Cancel(context.Context, string) (store.Job, error)
	Retry(context.Context, string) (store.Job, error)
	Logs(context.Context, string) (string, error)
}

type MultiBackend struct {
	Names []string
	Open  func(context.Context, string) (Backend, error)
}

func (m MultiBackend) List(ctx context.Context) ([]store.Job, error) {
	result := jobview.Collect(ctx, m.Names, func(callCtx context.Context, name string) ([]store.Job, error) {
		backend, err := m.Open(callCtx, name)
		if err != nil {
			return nil, err
		}
		return backend.List(callCtx)
	})
	if len(result.Errors) == 0 {
		return result.Jobs, nil
	}
	parts := make([]string, 0, len(result.Errors))
	for _, failure := range result.Errors {
		parts = append(parts, failure.Executor+": "+failure.Error)
	}
	return result.Jobs, fmt.Errorf("incomplete job list: %s", strings.Join(parts, "; "))
}
func (m MultiBackend) forJob(ctx context.Context, id string) (Backend, error) {
	executor, _, ok := strings.Cut(id, ":")
	if !ok {
		return nil, fmt.Errorf("job ID lacks executor")
	}
	for _, name := range m.Names {
		if name == executor {
			return m.Open(ctx, name)
		}
	}
	return nil, fmt.Errorf("executor %q is not selected", executor)
}
func (m MultiBackend) Cancel(ctx context.Context, id string) (store.Job, error) {
	b, e := m.forJob(ctx, id)
	if e != nil {
		return store.Job{}, e
	}
	return b.Cancel(ctx, id)
}
func (m MultiBackend) Retry(ctx context.Context, id string) (store.Job, error) {
	b, e := m.forJob(ctx, id)
	if e != nil {
		return store.Job{}, e
	}
	return b.Retry(ctx, id)
}
func (m MultiBackend) Logs(ctx context.Context, id string) (string, error) {
	b, e := m.forJob(ctx, id)
	if e != nil {
		return "", e
	}
	return b.Logs(ctx, id)
}

type Transferer interface {
	Submit(context.Context, string, string, protocol.TransferSpec) (store.Job, error)
	Preview(context.Context, string, string, protocol.TransferSpec) (protocol.TransferPreview, error)
	Page(context.Context, string, string, int, int) (protocol.PreviewPage, error)
}

type TransfererFuncs struct {
	SubmitFunc  func(context.Context, string, string, protocol.TransferSpec) (store.Job, error)
	PreviewFunc func(context.Context, string, string, protocol.TransferSpec) (protocol.TransferPreview, error)
	PageFunc    func(context.Context, string, string, int, int) (protocol.PreviewPage, error)
}

func (f TransfererFuncs) Submit(ctx context.Context, source, destination string, spec protocol.TransferSpec) (store.Job, error) {
	if f.SubmitFunc == nil {
		return store.Job{}, fmt.Errorf("transfer submission is unavailable")
	}
	return f.SubmitFunc(ctx, source, destination, spec)
}

func (f TransfererFuncs) Preview(ctx context.Context, source, destination string, spec protocol.TransferSpec) (protocol.TransferPreview, error) {
	if f.PreviewFunc == nil {
		return protocol.TransferPreview{}, fmt.Errorf("transfer preview is unavailable")
	}
	return f.PreviewFunc(ctx, source, destination, spec)
}
func (f TransfererFuncs) Page(ctx context.Context, executor, id string, offset, limit int) (protocol.PreviewPage, error) {
	if f.PageFunc == nil {
		return protocol.PreviewPage{}, fmt.Errorf("preview paging is unavailable")
	}
	return f.PageFunc(ctx, executor, id, offset, limit)
}

type RemoteBackend struct {
	Client agent.Client
	Node   model.Node
}

func (b RemoteBackend) call(ctx context.Context, method string, params any, result any) error {
	response, err := b.Client.Call(ctx, b.Node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: method, Params: params})
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(response.Result, result)
}
func (b RemoteBackend) List(ctx context.Context) ([]store.Job, error) {
	var jobs []store.Job
	err := b.call(ctx, "job.list", map[string]any{}, &jobs)
	return jobs, err
}
func (b RemoteBackend) Cancel(ctx context.Context, id string) (store.Job, error) {
	var job store.Job
	err := b.call(ctx, "job.cancel", map[string]string{"job_id": id}, &job)
	return job, err
}
func (b RemoteBackend) Retry(ctx context.Context, id string) (store.Job, error) {
	var job store.Job
	err := b.call(ctx, "job.retry", map[string]string{"job_id": id}, &job)
	return job, err
}
func (b RemoteBackend) Logs(ctx context.Context, id string) (string, error) {
	var out string
	truncated := false
	for _, stream := range []string{"stdout", "stderr"} {
		var chunk protocol.LogChunk
		err := b.call(ctx, "log.read", protocol.LogRead{JobID: id, Stream: stream, Limit: 64 * 1024, Tail: true}, &chunk)
		if err != nil {
			return "", err
		}
		truncated = truncated || chunk.Truncated
		if chunk.Data == "" {
			continue
		}
		if chunk.Offset > 0 {
			out += fmt.Sprintf("[%s, last 64 KiB]\n%s", stream, chunk.Data)
		} else {
			out += fmt.Sprintf("[%s]\n%s", stream, chunk.Data)
		}
	}
	if truncated {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "The store truncated this log at 10 MiB.\n"
	}
	return out, nil
}
