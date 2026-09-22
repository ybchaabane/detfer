package tui

import (
	"context"
	"remote-xfer/internal/store"
	"strings"
	"testing"
)

type fakeBackend struct{ jobs []store.Job }

func (f fakeBackend) List(context.Context) ([]store.Job, error)         { return f.jobs, nil }
func (f fakeBackend) Cancel(context.Context, string) (store.Job, error) { return f.jobs[0], nil }
func (f fakeBackend) Retry(context.Context, string) (store.Job, error)  { return f.jobs[0], nil }
func (f fakeBackend) Logs(context.Context, string) (string, error)      { return "log", nil }
func TestModelRendersJobs(t *testing.T) {
	m := New(fakeBackend{jobs: []store.Job{{ID: "gamma:abc", State: store.Running}}})
	if !strings.Contains(m.View(), "ssh-xfer jobs") {
		t.Fatal("missing title")
	}
}
