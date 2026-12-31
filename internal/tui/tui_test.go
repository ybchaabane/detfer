package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("NO_COLOR", "1")
	os.Exit(m.Run())
}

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

func TestUnavailableExecutorWarningKeepsOnlyReachableJobs(t *testing.T) {
	m := New(fakeBackend{})
	updated, _ := m.Update(jobsMsg{jobs: []store.Job{{ID: "good:one"}, {ID: "bad:old"}}})
	m = updated.(Model)
	updated, _ = m.Update(jobsMsg{jobs: []store.Job{{ID: "good:one"}}, err: errors.New("incomplete job list: bad: offline")})
	m = updated.(Model)
	view := m.View()
	if !strings.Contains(view, "good:one") || !strings.Contains(view, "bad: offline") || strings.Contains(view, "bad:old") {
		t.Fatalf("partial executor refresh hid reachable jobs or showed stale ones:\n%s", view)
	}
}

func TestLateListRefreshDoesNotUnlockTransferPreview(t *testing.T) {
	m := NewWithTransferer(fakeBackend{}, &fakeTransferer{}, nil)
	m.view = formView
	m.loading = true
	updated, _ := m.Update(jobsMsg{err: errors.New("executor offline")})
	m = updated.(Model)
	if !m.loading || m.err != nil || m.view != formView {
		t.Fatalf("late list refresh changed active transfer form: %+v", m)
	}
}

type fakeBackend struct{ jobs []store.Job }

func (f fakeBackend) List(context.Context) ([]store.Job, error)         { return f.jobs, nil }
func (f fakeBackend) Cancel(context.Context, string) (store.Job, error) { return f.jobs[0], nil }
func (f fakeBackend) Retry(context.Context, string) (store.Job, error)  { return f.jobs[0], nil }
func (f fakeBackend) Logs(context.Context, string) (string, error)      { return "log", nil }
func TestModelRendersJobs(t *testing.T) {
	m := New(fakeBackend{jobs: []store.Job{{ID: "gamma:abc", State: store.Running}}})
	if !strings.Contains(m.View(), "detfer jobs") {
		t.Fatal("missing title")
	}
}

func TestModelOpensTransferFormWithTransferer(t *testing.T) {
	m := NewWithTransferer(fakeBackend{}, &fakeTransferer{}, nil)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !strings.Contains(updated.View(), "New transfer") {
		t.Fatal("new transfer form did not open")
	}
}

type fakeTransferer struct {
	options       protocol.TransferSpec
	submitOptions protocol.TransferSpec
	pageCalls     int
	submits       int
}

func (f *fakeTransferer) Submit(_ context.Context, _, _ string, options protocol.TransferSpec) (store.Job, error) {
	f.submits++
	f.submitOptions = options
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

func TestPreviewPageDownShowsCurrentPageBeforeFetchingNext(t *testing.T) {
	transferer := &fakeTransferer{}
	m := NewWithTransferer(fakeBackend{}, transferer, nil)
	changes := make([]protocol.PreviewChange, 8)
	for i := range changes {
		changes[i] = protocol.PreviewChange{DestinationPath: fmt.Sprintf("/tmp/file-%d", i), Action: "add"}
	}
	updated, _ := m.Update(tea.WindowSizeMsg{Height: 20})
	updated, _ = updated.Update(previewMsg{preview: protocol.TransferPreview{Executor: "executor", PreviewID: "preview", Changes: changes, NextOffset: 200}})
	updated, cmd := updated.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = updated.(Model)
	if cmd != nil || m.previewOffset != 0 || transferer.pageCalls != 0 || m.scroll == 0 {
		t.Fatalf("PageDown skipped visible changes: %+v", m)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = updated.(Model)
	if cmd != nil || !strings.Contains(m.View(), "/tmp/file-7") {
		t.Fatalf("PageDown skipped the end of the current page: %+v", m)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if cmd == nil {
		t.Fatal("PageDown did not fetch the next page after reaching the end")
	}
	updated, _ = updated.Update(cmd())
	m = updated.(Model)
	if transferer.pageCalls != 1 || m.previewOffset != 200 {
		t.Fatalf("next page was not loaded: %+v", m)
	}
}

func TestTransferFormRequiresPreviewAndKeepsOptions(t *testing.T) {
	transferer := &fakeTransferer{}
	m := NewWithTransferer(fakeBackend{}, transferer, []string{"alpha-work", "gamma-project"})
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	m.source, m.destination, m.focus = "alpha-work:file", "gamma-project:file", 2
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	m = updated.(Model)
	if !m.options.Overwrite {
		t.Fatal("overwrite option was not toggled")
	}
	m.focus = 5
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	m = updated.(Model)
	m.exclude, m.bwlimit, m.focus = "*.tmp, scratch", "10m", 8
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected preview command")
	}
	updated, _ = updated.Update(cmd())
	if !strings.Contains(updated.View(), "Transfer preview") {
		t.Fatal("preview view did not open")
	}
	if !transferer.options.DryRun || !transferer.options.Overwrite || !transferer.options.Compress || transferer.submits != 0 {
		t.Fatalf("form bypassed preview or lost options: %+v", transferer)
	}
	if len(transferer.options.Exclude) != 2 || transferer.options.Exclude[0] != "*.tmp" || transferer.options.BWLimit != "10m" {
		t.Fatalf("form lost rsync flags: %+v", transferer.options)
	}
}

func TestFormTabCompletesLocationNames(t *testing.T) {
	m := NewWithTransferer(fakeBackend{}, &fakeTransferer{}, []string{"alpha-work", "alpha-scratch", "gamma-project"})
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	m.source = "g"
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.source != "gamma-project:" || m.focus != 0 {
		t.Fatalf("unique location was not completed: %+v", m)
	}
	m.source = "alpha"
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.source != "alpha-" || m.focus != 0 {
		t.Fatalf("shared prefix was not completed: %q", m.source)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = updated.(Model)
	if m.focus != 1 {
		t.Fatalf("tab did not move on after completion stalled: focus=%d", m.focus)
	}
}

func TestPreviewRequiresConfirmationAndSubmitsOriginalOptions(t *testing.T) {
	transferer := &fakeTransferer{}
	m := NewWithTransferer(fakeBackend{}, transferer, nil)
	m.source, m.destination = "alpha-work:file", "gamma-project:file"
	m.options = protocol.TransferSpec{DryRun: true, Verify: true, Contents: true}
	preview := protocol.TransferPreview{Source: "/source/file", Destination: "/destination/file", Complete: true, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	updated, _ := m.Update(previewMsg{preview: preview})
	m = updated.(Model)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = updated.(Model)
	if cmd != nil || m.view != confirmView || transferer.submits != 0 {
		t.Fatalf("preview submitted before confirmation: %+v", m)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	if m.view != previewView || transferer.submits != 0 {
		t.Fatal("rejecting submission did not return to preview")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if cmd == nil {
		t.Fatal("confirmed preview did not start submission")
	}
	updated, _ = updated.Update(cmd())
	m = updated.(Model)
	if transferer.submits != 1 || transferer.submitOptions.DryRun || !transferer.submitOptions.Verify || !transferer.submitOptions.Contents || m.view != jobsView {
		t.Fatalf("preview submission = %+v, model = %+v", transferer.submitOptions, m)
	}
}

func TestSubmittedJobBecomesSelectedEvenWhenFilterWasActive(t *testing.T) {
	m := New(fakeBackend{})
	m.filter = "completed"
	updated, _ := m.Update(jobsMsg{jobs: []store.Job{{ID: "gamma:old", State: store.Completed}}})
	updated, _ = updated.Update(submitMsg{job: store.Job{ID: "gamma:new", State: store.Running}})
	m = updated.(Model)
	if m.filter != "all" || m.selectJobID != "gamma:new" {
		t.Fatalf("new job is hidden by the previous filter: %+v", m)
	}
	updated, _ = m.Update(jobsMsg{jobs: []store.Job{{ID: "gamma:new", State: store.Running}, {ID: "gamma:old", State: store.Completed}}})
	m = updated.(Model)
	if m.jobs[m.selected].ID != "gamma:new" || m.selectJobID != "" {
		t.Fatalf("new job was not selected after refresh: %+v", m)
	}
}

func TestIncompleteConflictAndExpiredPreviewsCannotSubmit(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for name, preview := range map[string]protocol.TransferPreview{
		"incomplete": {Complete: false, ExpiresAt: expires},
		"conflict":   {Complete: true, DestinationConflict: true, ExpiresAt: expires},
		"expired":    {Complete: true, ExpiresAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewWithTransferer(fakeBackend{}, &fakeTransferer{}, nil)
			updated, _ := m.Update(previewMsg{preview: preview})
			updated, cmd := updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
			m = updated.(Model)
			if cmd != nil || m.view != previewView || !strings.Contains(m.View(), "Submit unavailable") {
				t.Fatalf("unsafe preview offered submission: %+v", m)
			}
		})
	}
}

func TestJobsViewportKeepsSelectionVisibleDuringRefresh(t *testing.T) {
	jobs := make([]store.Job, 12)
	for i := range jobs {
		jobs[i] = store.Job{ID: fmt.Sprintf("executor:%02d", i)}
	}
	m := New(fakeBackend{jobs: jobs})
	updated, _ := m.Update(tea.WindowSizeMsg{Height: 8, Width: 60})
	updated, _ = updated.Update(jobsMsg{jobs: jobs})
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = updated.(Model)
	view := m.View()
	if !strings.Contains(view, "> executor:03") || strings.Contains(view, "executor:00") || !strings.Contains(view, "12]") {
		t.Fatalf("selection escaped jobs viewport:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if len([]rune(line)) >= 60 {
			t.Fatalf("jobs view overflowed terminal width: %q", line)
		}
	}
	m.loading = true
	if view = m.View(); !strings.Contains(view, "executor:03") || !strings.Contains(view, "refreshing") {
		t.Fatalf("refresh hid reachable jobs:\n%s", view)
	}
}

func TestEmptyJobsDoNotOpenLogsAndFormAcceptsSpaces(t *testing.T) {
	m := NewWithTransferer(fakeBackend{}, &fakeTransferer{}, nil)
	updated, _ := m.Update(jobsMsg{})
	updated, cmd := updated.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m = updated.(Model)
	if cmd != nil || m.view != jobsView {
		t.Fatal("empty jobs list opened a log view")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("src:café")})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	if m.source != "src:café " {
		t.Fatalf("space was not entered in path: %q", m.source)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = updated.(Model)
	if m.source != "src:caf" {
		t.Fatalf("backspace broke UTF-8 path: %q", m.source)
	}
}

func TestPreviewWrapsExactPathsAndLimitsDiagnostics(t *testing.T) {
	m := New(fakeBackend{})
	m.width = 40
	m.preview = protocol.TransferPreview{
		Source:      "/source/" + strings.Repeat("a", 70) + "/tail",
		Destination: "/destination/" + strings.Repeat("b", 70) + "/tail",
		Stderr:      strings.Repeat("failure detail\n", 1000),
	}
	content := m.previewContent()
	joined := strings.ReplaceAll(content, "\n  ", "")
	if !strings.Contains(joined, m.preview.Source) || !strings.Contains(joined, m.preview.Destination) || !strings.Contains(content, "diagnostic shortened") {
		t.Fatalf("preview lost exact paths or diagnostic limit: %q", content[:min(len(content), 200)])
	}
	for _, line := range strings.Split(content, "\n") {
		if len([]rune(line)) >= m.width {
			t.Fatalf("preview overflowed terminal width: %q", line)
		}
	}
}

func TestLogsRenderControlCharactersAsText(t *testing.T) {
	m := New(fakeBackend{})
	m.view = logsView
	updated, _ := m.Update(logsMsg{text: "progress\r100%\n\x1b[31merror"})
	m = updated.(Model)
	if strings.ContainsAny(m.logs, "\r\x1b") || !strings.Contains(m.logs, "progress\n100%") || !strings.Contains(m.logs, "\\x1B[31m") {
		t.Fatalf("log display retained terminal controls: %q", m.logs)
	}
}

func TestLogsRefreshOnTickAndFollowTail(t *testing.T) {
	jobs := []store.Job{{ID: "executor:one", Executor: "executor", State: store.Running}}
	m := New(fakeBackend{jobs: jobs})
	m.jobs = jobs
	m.view = logsView
	m.height = 8
	updated, cmd := m.Update(tickMsg{})
	m = updated.(Model)
	if cmd == nil || !m.loading {
		t.Fatal("logs view did not refresh on tick")
	}
	updated, _ = m.Update(logsMsg{text: strings.Repeat("line\n", 20)})
	m = updated.(Model)
	if m.scroll != m.scrollLimit() {
		t.Fatalf("first log load did not follow the tail: scroll=%d limit=%d", m.scroll, m.scrollLimit())
	}
	m.scroll = 0
	updated, _ = m.Update(logsMsg{text: strings.Repeat("line\n", 24)})
	m = updated.(Model)
	if m.scroll != 0 {
		t.Fatalf("scrolled-up log view jumped to %d", m.scroll)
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

func TestDetailsScrollToFullPathsAtNarrowWidth(t *testing.T) {
	job := store.Job{ID: "executor:long", Spec: protocol.TransferSpec{Source: "/source/" + strings.Repeat("a", 90) + "/end", Destination: "/destination/" + strings.Repeat("b", 90) + "/destination-end"}}
	m := New(fakeBackend{jobs: []store.Job{job}})
	updated, _ := m.Update(tea.WindowSizeMsg{Height: 10, Width: 40})
	updated, _ = updated.Update(jobsMsg{jobs: []store.Job{job}})
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.view != detailView || !strings.Contains(m.View(), "Job details") {
		t.Fatalf("details did not open: %+v", m)
	}
	for i := 0; i < 10 && !strings.Contains(m.View(), "/destination-end"); i++ {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
		m = updated.(Model)
	}
	if !strings.Contains(m.View(), "/destination-end") {
		t.Fatalf("full path was not reachable by scrolling:\n%s", m.View())
	}
	for _, line := range strings.Split(m.View(), "\n") {
		if len([]rune(line)) >= m.width {
			t.Fatalf("details overflowed terminal width: %q", line)
		}
	}
}

func TestJobsShowProgressBarAndSummary(t *testing.T) {
	jobs := []store.Job{{
		ID:       "gamma:run",
		State:    store.Running,
		Progress: &store.Progress{Percent: 40, BytesTransferred: 40, TotalBytes: 100},
		Route:    model.Route{Source: model.LocationRef{Location: "alpha"}, Destination: model.LocationRef{Location: "gamma"}},
	}}
	m := New(fakeBackend{jobs: jobs})
	updated, _ := m.Update(jobsMsg{jobs: jobs})
	view := updated.View()
	if !strings.Contains(view, "[████░░░░░░]") || !strings.Contains(view, "40.0%") || !strings.Contains(view, "1 job · 1 active") {
		t.Fatalf("jobs view missed progress or summary:\n%s", view)
	}
}

func TestColorAppearsWhenEnabledAndHonorsNoColor(t *testing.T) {
	jobs := []store.Job{{ID: "gamma:run", State: store.Running}}
	m := New(fakeBackend{jobs: jobs})
	updated, _ := m.Update(jobsMsg{jobs: jobs})
	m = updated.(Model)
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	colored := m.View()
	if !strings.Contains(colored, "\x1b[") || !strings.Contains(colored, "gamma:run") {
		t.Fatalf("enabled color produced a plain or unreadable view:\n%q", colored)
	}
	t.Setenv("NO_COLOR", "1")
	plain := m.View()
	if strings.Contains(plain, "\x1b[") {
		t.Fatalf("NO_COLOR still emitted ANSI:\n%q", plain)
	}
}
