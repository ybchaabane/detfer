package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"route-xfer/internal/model"
	"route-xfer/internal/protocol"
	"route-xfer/internal/store"
)

type actionBackend struct {
	jobs      []store.Job
	cancelled int
	retried   int
	lastID    string
}

func (a *actionBackend) List(context.Context) ([]store.Job, error) { return a.jobs, nil }
func (a *actionBackend) Cancel(_ context.Context, id string) (store.Job, error) {
	a.cancelled++
	a.lastID = id
	return a.jobs[0], nil
}
func (a *actionBackend) Retry(_ context.Context, id string) (store.Job, error) {
	a.retried++
	return a.jobs[0], nil
}
func (a *actionBackend) Logs(context.Context, string) (string, error) { return "", nil }

func TestCancelRequiresConfirmation(t *testing.T) {
	backend := &actionBackend{jobs: []store.Job{{ID: "executor:one", Executor: "executor", State: store.Running}}}
	m := New(backend)
	updated, _ := m.Update(jobsMsg{jobs: backend.jobs})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = updated.(Model)
	if m.view != confirmView || backend.cancelled != 0 {
		t.Fatalf("cancel acted before confirmation: %+v", m)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	if backend.cancelled != 0 || m.view != jobsView {
		t.Fatal("cancel rejection failed")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	m = updated.(Model)
	updated, _ = m.Update(jobsMsg{jobs: []store.Job{{ID: "executor:other"}, {ID: "executor:one"}}})
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil {
		t.Fatal("confirmed cancel did not start")
	}
	updated, _ = updated.Update(cmd())
	if backend.cancelled != 1 || backend.lastID != "executor:one" {
		t.Fatalf("cancelled %d times, id=%s", backend.cancelled, backend.lastID)
	}
}

func TestRefreshPreservesSelectedJob(t *testing.T) {
	m := New(fakeBackend{})
	jobs := []store.Job{{ID: "executor:old"}, {ID: "executor:new"}}
	updated, _ := m.Update(jobsMsg{jobs: jobs})
	m = updated.(Model)
	m.selected = 1
	updated, _ = m.Update(jobsMsg{jobs: []store.Job{{ID: "executor:new"}, {ID: "executor:old"}}})
	m = updated.(Model)
	if m.jobs[m.selected].ID != "executor:new" {
		t.Fatalf("selection moved to %s", m.jobs[m.selected].ID)
	}
}

func TestMultiBackendReturnsPartialJobsAndRoutesActions(t *testing.T) {
	good := &actionBackend{jobs: []store.Job{{ID: "good:one", Executor: "good"}}}
	multi := MultiBackend{Names: []string{"good", "bad"}, Open: func(_ context.Context, name string) (Backend, error) {
		if name == "bad" {
			return nil, errors.New("offline")
		}
		return good, nil
	}}
	jobs, err := multi.List(context.Background())
	if len(jobs) != 1 || err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("jobs=%+v err=%v", jobs, err)
	}
	if _, err := multi.Cancel(context.Background(), "good:one"); err != nil || good.cancelled != 1 {
		t.Fatalf("action err=%v cancelled=%d", err, good.cancelled)
	}
}

type fakeBackend struct{ jobs []store.Job }

func (f fakeBackend) List(context.Context) ([]store.Job, error)         { return f.jobs, nil }
func (f fakeBackend) Cancel(context.Context, string) (store.Job, error) { return f.jobs[0], nil }
func (f fakeBackend) Retry(context.Context, string) (store.Job, error)  { return f.jobs[0], nil }
func (f fakeBackend) Logs(context.Context, string) (string, error)      { return "log", nil }
func TestModelRendersJobs(t *testing.T) {
	m := New(fakeBackend{jobs: []store.Job{{ID: "gamma:abc", State: store.Running}}})
	if !strings.Contains(m.View(), "route-xfer jobs") {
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
	options   protocol.TransferSpec
	pageCalls int
}

func (f *fakeTransferer) Submit(context.Context, string, string, protocol.TransferSpec) (store.Job, error) {
	return store.Job{ID: "gamma:new"}, nil
}

func (f *fakeTransferer) Preview(_ context.Context, _, _ string, options protocol.TransferSpec) (protocol.TransferPreview, error) {
	f.options = options
	return protocol.TransferPreview{ExitCode: 0, Source: "alpha:/source", Destination: "/tmp/destination", Executor: "executor", PreviewID: "preview", NextOffset: 200, Changes: []protocol.PreviewChange{{DestinationPath: "/tmp/first", Action: "add"}}}, nil
}
func (f *fakeTransferer) Page(_ context.Context, _, _ string, offset, _ int) (protocol.PreviewPage, error) {
	f.pageCalls++
	if offset == 200 {
		return protocol.PreviewPage{Changes: []protocol.PreviewChange{{DestinationPath: "/tmp/second", Action: "update"}}}, nil
	}
	return protocol.PreviewPage{Changes: []protocol.PreviewChange{{DestinationPath: "/tmp/first", Action: "add"}}, NextOffset: 200}, nil
}

func TestPreviewPageNavigation(t *testing.T) {
	transferer := &fakeTransferer{}
	m := NewWithTransferer(fakeBackend{}, transferer, nil)
	updated, _ := m.Update(previewMsg{preview: protocol.TransferPreview{Executor: "executor", PreviewID: "preview", NextOffset: 200, Changes: []protocol.PreviewChange{{DestinationPath: "/tmp/first", Action: "add"}}}})
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if cmd == nil {
		t.Fatal("no next page command")
	}
	updated, _ = updated.Update(cmd())
	m = updated.(Model)
	if transferer.pageCalls != 1 || m.previewOffset != 200 || !strings.Contains(m.View(), "/tmp/second") {
		t.Fatalf("next page failed: %+v", m)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if cmd == nil {
		t.Fatal("no previous page command")
	}
	updated, _ = updated.Update(cmd())
	m = updated.(Model)
	if m.previewOffset != 0 || !strings.Contains(m.View(), "/tmp/first") {
		t.Fatalf("previous page failed: %+v", m)
	}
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
