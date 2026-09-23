package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"remote-xfer/internal/agent"
	"remote-xfer/internal/model"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
)

type Backend interface {
	List(context.Context) ([]store.Job, error)
	Cancel(context.Context, string) (store.Job, error)
	Retry(context.Context, string) (store.Job, error)
	Logs(context.Context, string) (string, error)
}
type Submitter interface {
	Submit(context.Context, string, string) (store.Job, error)
}
type SubmitterFunc func(context.Context, string, string) (store.Job, error)

func (f SubmitterFunc) Submit(ctx context.Context, source, destination string) (store.Job, error) {
	return f(ctx, source, destination)
}

type Transferer interface {
	Submit(context.Context, string, string, protocol.TransferSpec) (store.Job, error)
	Preview(context.Context, string, string, protocol.TransferSpec) (protocol.TransferPreview, error)
}

type TransfererFuncs struct {
	SubmitFunc  func(context.Context, string, string, protocol.TransferSpec) (store.Job, error)
	PreviewFunc func(context.Context, string, string, protocol.TransferSpec) (protocol.TransferPreview, error)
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
	for _, stream := range []string{"stdout", "stderr"} {
		var chunk protocol.LogChunk
		err := b.call(ctx, "log.read", protocol.LogRead{JobID: id, Stream: stream, Limit: 64 * 1024}, &chunk)
		if err != nil {
			return "", err
		}
		if chunk.Data != "" {
			out += fmt.Sprintf("[%s]\n%s", stream, chunk.Data)
		}
	}
	return out, nil
}
