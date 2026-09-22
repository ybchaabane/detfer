package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"remote-xfer/internal/store"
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

func TestModelOpensTransferFormWhenSubmitterConfigured(t *testing.T) {
	submitter := SubmitterFunc(func(context.Context, string, string) (store.Job, error) {
		return store.Job{ID: "gamma:new"}, nil
	})
	m := NewWithSubmitter(fakeBackend{}, submitter)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !strings.Contains(updated.View(), "New transfer") {
		t.Fatal("new transfer form did not open")
	}
}
