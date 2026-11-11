package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"remote-xfer/internal/model"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
)

type fakeBackend struct{ jobs []store.Job }

func (f fakeBackend) List(context.Context) ([]store.Job, error)         { return f.jobs, nil }
func (f fakeBackend) Cancel(context.Context, string) (store.Job, error) { return f.jobs[0], nil }
func (f fakeBackend) Retry(context.Context, string) (store.Job, error)  { return f.jobs[0], nil }
func (f fakeBackend) Logs(context.Context, string) (string, error)      { return "log", nil }
func TestModelRendersJobs(t *testing.T) {
	m := New(fakeBackend{jobs: []store.Job{{ID: "gamma:abc", State: store.Running}}})
	if !strings.Contains(m.View(), "remote-xfer jobs") {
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

type fakeTransferer struct {
	options protocol.TransferSpec
}

func (f *fakeTransferer) Submit(context.Context, string, string, protocol.TransferSpec) (store.Job, error) {
	return store.Job{ID: "gamma:new"}, nil
}

func (f *fakeTransferer) Preview(_ context.Context, _, _ string, options protocol.TransferSpec) (protocol.TransferPreview, error) {
	f.options = options
	return protocol.TransferPreview{ExitCode: 0, Source: "alpha:/source", Destination: "/tmp/destination"}, nil
}

func TestTransferFormTogglesDryRunAndPreviews(t *testing.T) {
	transferer := &fakeTransferer{}
	m := NewWithTransferer(fakeBackend{}, transferer, []string{"alpha-work", "gamma-project"})
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	m.source, m.destination, m.focus = "alpha-work:file", "gamma-project:file", 2
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	m = updated.(Model)
	if !m.options.DryRun {
		t.Fatal("dry-run option was not toggled")
	}
	m.focus = 5
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected preview command")
	}
	updated, _ = updated.Update(cmd())
	if !strings.Contains(updated.View(), "Transfer preview") {
		t.Fatal("preview view did not open")
	}
	if !transferer.options.DryRun {
		t.Fatal("preview did not receive dry-run option")
	}
}

func TestModelFiltersAndShowsJobDetails(t *testing.T) {
	jobs := []store.Job{
		{ID: "gamma:done", State: store.Completed, Route: model.Route{Source: model.LocationRef{Location: "alpha"}, Destination: model.LocationRef{Location: "gamma"}}},
		{ID: "gamma:failed", State: store.Failed, Route: model.Route{Source: model.LocationRef{Location: "alpha"}, Destination: model.LocationRef{Location: "gamma"}}},
	}
	m := New(fakeBackend{jobs: jobs})
	updated, _ := m.Update(jobsMsg{jobs: jobs})
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	if !strings.Contains(updated.View(), "filter: active") {
		t.Fatal("filter did not advance")
	}
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	if !strings.Contains(updated.View(), "filter: completed") {
		t.Fatal("completed filter did not activate")
	}
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(updated.View(), "Job details") {
		t.Fatal("job details did not open")
	}
}
