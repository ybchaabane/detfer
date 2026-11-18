package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"route-xfer/internal/protocol"
	"route-xfer/internal/store"
)

type view string

const (
	jobsView    view = "jobs"
	detailView  view = "detail"
	logsView    view = "logs"
	formView    view = "form"
	previewView view = "preview"
	confirmView view = "confirm"
)

type Model struct {
	backend   Backend
	transfer  Transferer
	locations []string

	allJobs  []store.Job
	jobs     []store.Job
	selected int
	filter   string

	logs          string
	preview       protocol.TransferPreview
	previewOffset int
	scroll        int
	height        int
	confirmAction string
	confirmJobID  string
	view          view
	loading       bool
	err           error

	source, destination string
	options             protocol.TransferSpec
	focus               int
}

func New(backend Backend) Model {
	return Model{backend: backend, view: jobsView, loading: true, filter: "all"}
}

func NewWithSubmitter(backend Backend, submitter Submitter) Model {
	m := New(backend)
	m.transfer = submitterAdapter{submitter: submitter}
	return m
}

func NewWithTransferer(backend Backend, transfer Transferer, locations []string) Model {
	m := New(backend)
	m.transfer = transfer
	m.locations = append([]string(nil), locations...)
	sort.Strings(m.locations)
	return m
}

type submitterAdapter struct{ submitter Submitter }

func (a submitterAdapter) Submit(ctx context.Context, source, destination string, _ protocol.TransferSpec) (store.Job, error) {
	return a.submitter.Submit(ctx, source, destination)
}

func (a submitterAdapter) Preview(context.Context, string, string, protocol.TransferSpec) (protocol.TransferPreview, error) {
	return protocol.TransferPreview{}, fmt.Errorf("transfer preview is unavailable")
}
func (a submitterAdapter) Page(context.Context, string, string, int, int) (protocol.PreviewPage, error) {
	return protocol.PreviewPage{}, fmt.Errorf("preview paging is unavailable")
}

type jobsMsg struct {
	jobs []store.Job
	err  error
}
type actionMsg struct {
	job store.Job
	err error
}
type logsMsg struct {
	text string
	err  error
}
type submitMsg struct {
	job store.Job
	err error
}
type previewMsg struct {
	preview protocol.TransferPreview
	err     error
}
type previewPageMsg struct {
	page   protocol.PreviewPage
	offset int
	err    error
}
type tickMsg struct{}

func (m Model) Init() tea.Cmd { return tea.Batch(m.refresh, tick()) }

func tick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) refresh() tea.Msg {
	jobs, err := m.backend.List(context.Background())
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].ID < jobs[j].ID
		}
		return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
	})
	return jobsMsg{jobs: jobs, err: err}
}
func (m Model) loadPreviewPage(offset int) tea.Msg {
	page, err := m.transfer.Page(context.Background(), m.preview.Executor, m.preview.PreviewID, offset, protocol.PreviewPageSize)
	return previewPageMsg{page: page, offset: offset, err: err}
}

func (m Model) action(method, id string) tea.Cmd {
	return func() tea.Msg {
		var job store.Job
		var err error
		if method == "cancel" {
			job, err = m.backend.Cancel(context.Background(), id)
		} else {
			job, err = m.backend.Retry(context.Background(), id)
		}
		return actionMsg{job: job, err: err}
	}
}

func (m Model) loadLogs() tea.Cmd {
	if len(m.jobs) == 0 {
		return nil
	}
	id := m.jobs[m.selected].ID
	return func() tea.Msg {
		text, err := m.backend.Logs(context.Background(), id)
		return logsMsg{text: text, err: err}
	}
}

func (m Model) submit() tea.Cmd {
	source, destination, options := m.source, m.destination, m.options
	return func() tea.Msg {
		if m.transfer == nil {
			return submitMsg{err: fmt.Errorf("transfer submission is unavailable")}
		}
		if options.DryRun {
			preview, err := m.transfer.Preview(context.Background(), source, destination, options)
			return previewMsg{preview: preview, err: err}
		}
		job, err := m.transfer.Submit(context.Background(), source, destination, options)
		return submitMsg{job: job, err: err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
	case tea.KeyMsg:
		if m.view == confirmView {
			switch msg.String() {
			case "y", "Y":
				action := m.confirmAction
				m.view = jobsView
				m.loading = true
				return m, m.action(action, m.confirmJobID)
			case "n", "N", "esc", "q":
				m.view = jobsView
			}
			return m, nil
		}
		if m.view == logsView || m.view == previewView {
			if m.loading && (msg.String() == "pgdown" || msg.String() == "pagedown" || msg.String() == "pgup" || msg.String() == "pageup") {
				return m, nil
			}
			switch msg.String() {
			case "up", "k":
				if m.scroll > 0 {
					m.scroll--
				}
				return m, nil
			case "down", "j":
				m.scroll++
				return m, nil
			case "pgdown", "pagedown":
				if m.view == previewView && m.preview.NextOffset > 0 {
					m.loading = true
					return m, func() tea.Msg { return m.loadPreviewPage(m.preview.NextOffset) }
				}
				m.scroll += m.visibleLines()
				return m, nil
			case "pgup", "pageup":
				if m.view == previewView && m.previewOffset > 0 {
					m.loading = true
					offset := m.previewOffset - protocol.PreviewPageSize
					if offset < 0 {
						offset = 0
					}
					return m, func() tea.Msg { return m.loadPreviewPage(offset) }
				}
				m.scroll -= m.visibleLines()
				if m.scroll < 0 {
					m.scroll = 0
				}
				return m, nil
			}
		}
		if m.view == logsView || m.view == detailView || m.view == previewView {
			if msg.String() == "esc" || msg.String() == "q" {
				m.view = jobsView
				m.scroll = 0
			}
			return m, nil
		}
		if m.view == formView {
			return m.updateForm(msg)
		}
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "r":
			m.loading = true
			return m, m.refresh
		case "f":
			m.nextFilter()
		case "up", "k":
			if m.selected > 0 {
				m.selected--
			}
		case "down", "j":
			if m.selected < len(m.jobs)-1 {
				m.selected++
			}
		case "enter", "d":
			if len(m.jobs) > 0 {
				m.view = detailView
			}
		case "l":
			m.view = logsView
			m.scroll = 0
			m.loading = true
			return m, m.loadLogs()
		case "c":
			if len(m.jobs) > 0 {
				m.confirmAction = "cancel"
				m.confirmJobID = m.jobs[m.selected].ID
				m.view = confirmView
			}
		case "R":
			if len(m.jobs) > 0 {
				m.confirmAction = "retry"
				m.confirmJobID = m.jobs[m.selected].ID
				m.view = confirmView
			}
		case "n":
			if m.transfer != nil {
				m.view = formView
				m.source = ""
				m.destination = ""
				m.options = protocol.TransferSpec{}
				m.focus = 0
				m.err = nil
			}
		}
	case jobsMsg:
		selectedID := ""
		if len(m.jobs) > 0 && m.selected < len(m.jobs) {
			selectedID = m.jobs[m.selected].ID
		}
		m.allJobs = msg.jobs
		m.applyFilter()
		for i, job := range m.jobs {
			if job.ID == selectedID {
				m.selected = i
				break
			}
		}
		m.err = msg.err
		m.loading = false
	case actionMsg:
		m.err = msg.err
		m.loading = false
		if msg.err == nil {
			for i := range m.allJobs {
				if m.allJobs[i].ID == msg.job.ID {
					m.allJobs[i] = msg.job
				}
			}
			m.applyFilter()
		}
	case logsMsg:
		m.logs = msg.text
		m.scroll = 0
		m.err = msg.err
		m.loading = false
	case submitMsg:
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			m.view = jobsView
			m.loading = true
			return m, m.refresh
		}
	case previewMsg:
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			m.preview = msg.preview
			m.previewOffset = 0
			m.scroll = 0
			m.view = previewView
		}
	case previewPageMsg:
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			m.preview.Changes = msg.page.Changes
			m.preview.NextOffset = msg.page.NextOffset
			m.previewOffset = msg.offset
			m.scroll = 0
		}
	case tickMsg:
		if (m.view == jobsView || m.view == detailView) && !m.loading {
			m.loading = true
			return m, tea.Batch(m.refresh, tick())
		}
		return m, tick()
	}
	return m, nil
}
func (m Model) visibleLines() int {
	if m.height > 10 {
		return m.height - 10
	}
	return 20
}
func (m Model) visible(text string) string {
	lines := strings.Split(text, "\n")
	start := m.scroll
	if start > len(lines)-1 {
		start = len(lines) - 1
	}
	if start < 0 {
		start = 0
	}
	end := start + m.visibleLines()
	if end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[start:end], "\n")
}

func (m *Model) nextFilter() {
	filters := []string{"all", "active", "failed", "completed"}
	for i, filter := range filters {
		if m.filter == filter {
			m.filter = filters[(i+1)%len(filters)]
			m.applyFilter()
			return
		}
	}
	m.filter = "all"
	m.applyFilter()
}

func (m *Model) applyFilter() {
	m.jobs = nil
	for _, job := range m.allJobs {
		if m.filter == "failed" && job.State != store.Failed && job.State != store.AuthRequired && job.State != store.Interrupted {
			continue
		}
		if m.filter == "completed" && job.State != store.Completed {
			continue
		}
		if m.filter == "active" && (job.State == store.Completed || job.State == store.Failed || job.State == store.AuthRequired || job.State == store.Cancelled || job.State == store.Interrupted) {
			continue
		}
		m.jobs = append(m.jobs, job)
	}
	if m.selected >= len(m.jobs) {
		m.selected = len(m.jobs) - 1
	}
	if m.selected < 0 {
		m.selected = 0
	}
}

func (m Model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.view = jobsView
	case "tab", "down":
		m.focus = (m.focus + 1) % 6
	case "up":
		m.focus = (m.focus + 5) % 6
	case "backspace":
		if m.focus == 0 && len(m.source) > 0 {
			m.source = m.source[:len(m.source)-1]
		}
		if m.focus == 1 && len(m.destination) > 0 {
			m.destination = m.destination[:len(m.destination)-1]
		}
	case "space", " ":
		m.toggleOption()
	case "enter":
		if m.focus < 2 {
			m.focus++
		} else if m.focus < 5 {
			m.toggleOption()
			m.focus++
		} else if m.source == "" || m.destination == "" {
			m.err = fmt.Errorf("source and destination are required")
		} else {
			m.loading = true
			return m, m.submit()
		}
	default:
		if len(msg.Runes) > 0 {
			if m.focus == 0 {
				m.source += string(msg.Runes)
			} else if m.focus == 1 {
				m.destination += string(msg.Runes)
			}
		}
	}
	return m, nil
}

func (m *Model) toggleOption() {
	switch m.focus {
	case 2:
		m.options.DryRun = !m.options.DryRun
	case 3:
		m.options.Overwrite = !m.options.Overwrite
	case 4:
		m.options.Contents = !m.options.Contents
	case 5:
		m.options.Verify = !m.options.Verify
	}
}

func (m Model) View() string {
	var b strings.Builder
	if m.view == formView {
		b.WriteString("New transfer\n\n")
		if len(m.locations) > 0 {
			b.WriteString("Locations: " + strings.Join(m.locations, ", ") + "\n\n")
		}
		b.WriteString(field("Source", m.source, m.focus == 0))
		b.WriteString(field("Destination", m.destination, m.focus == 1))
		b.WriteString(check("Dry run", m.options.DryRun, m.focus == 2))
		b.WriteString(check("Overwrite", m.options.Overwrite, m.focus == 3))
		b.WriteString(check("Contents", m.options.Contents, m.focus == 4))
		b.WriteString(check("Verify SHA-256", m.options.Verify, m.focus == 5))
		if m.loading {
			b.WriteString("\nworking...\n")
		} else {
			b.WriteString("\nenter: next/toggle/submit  tab: next  space: toggle  esc: cancel\n")
		}
		if m.err != nil {
			b.WriteString("\nerror: " + m.err.Error() + "\n")
		}
		return b.String()
	}
	if m.view == previewView {
		b.WriteString("Transfer preview\n\n")
		b.WriteString(fmt.Sprintf("Source:      %s\nDestination: %s\nExists:      %t\nExit code:   %d\nChanges:     %d added, %d updated, %d metadata\n", m.preview.Source, m.preview.Destination, m.preview.DestinationExists, m.preview.ExitCode, m.preview.Counts.Added, m.preview.Counts.Updated, m.preview.Counts.Metadata))
		if m.preview.DestinationConflict {
			b.WriteString("Conflict:    destination exists; enable overwrite to submit\n")
		}
		var lines strings.Builder
		for _, change := range m.preview.Changes {
			lines.WriteString(fmt.Sprintf("%-9s %q (%s)\n", change.Action, change.DestinationPath, change.Itemize))
		}
		b.WriteString("\n" + m.visible(lines.String()))
		if m.preview.NextOffset > 0 {
			b.WriteString("\nMore changes: PageDown\n")
		}
		if m.previewOffset > 0 {
			b.WriteString("Previous changes: PageUp\n")
		}
		if m.preview.Stderr != "" {
			b.WriteString("\n[stderr]\n" + m.preview.Stderr)
		}
		if m.err != nil {
			b.WriteString("\nerror: " + m.err.Error() + "\n")
		}
		b.WriteString("\n↑/↓: scroll  PageUp/PageDown: pages  esc/q: back\n")
		return b.String()
	}
	if m.view == logsView {
		b.WriteString("Job logs\n\n")
		b.WriteString(m.visible(m.logs))
		if m.logs == "" {
			b.WriteString("(no logs)\n")
		}
		b.WriteString("\n\n↑/↓, PageUp/PageDown: scroll  esc/q: back\n")
		if m.err != nil {
			b.WriteString("\nerror: " + m.err.Error() + "\n")
		}
		return b.String()
	}
	if m.view == confirmView {
		return fmt.Sprintf("%s %s? (y/N)\n", strings.ToUpper(m.confirmAction), m.confirmJobID)
	}
	if m.view == detailView && len(m.jobs) > 0 {
		job := m.jobs[m.selected]
		b.WriteString("Job details\n\n")
		b.WriteString(fmt.Sprintf("ID:          %s\nState:       %s\nExecutor:    %s\nSource:      %s\nDestination: %s\n", job.ID, job.State, job.Executor, job.Spec.Source, job.Spec.Destination))
		if job.Progress != nil {
			b.WriteString(fmt.Sprintf("Progress:    %.1f%% (%d/%d bytes)\n", job.Progress.Percent, job.Progress.BytesTransferred, job.Progress.TotalBytes))
		}
		if job.Verification != nil {
			b.WriteString(fmt.Sprintf("Verified:    %d files, %d directories, %d symlinks (%s)\n", job.Verification.Files, job.Verification.Directories, job.Verification.Symlinks, job.Verification.Algorithm))
		}
		if job.Error != "" {
			b.WriteString("Error:       " + job.Error + "\n")
		}
		b.WriteString("\nesc/q: back\n")
		return b.String()
	}
	b.WriteString("route-xfer jobs [filter: " + m.filter + "]\n\n")
	if m.loading {
		b.WriteString("loading...\n")
	} else if len(m.jobs) == 0 {
		b.WriteString("No jobs.\n")
	} else {
		for i, job := range m.jobs {
			cursor := " "
			if i == m.selected {
				cursor = ">"
			}
			progress := ""
			if job.Progress != nil {
				progress = fmt.Sprintf(" %.1f%%", job.Progress.Percent)
			}
			b.WriteString(fmt.Sprintf("%s %-28s %-16s %-12s%s %s → %s\n", cursor, job.ID, job.State, job.Executor, progress, job.Route.Source.Location, job.Route.Destination.Location))
		}
	}
	if m.err != nil {
		b.WriteString("\nerror: " + m.err.Error() + "\n")
	}
	b.WriteString("\n↑/↓: select  enter/d: details  l: logs  n: new  f: filter  c: cancel  R: retry  r: refresh  q: quit\n")
	return b.String()
}

func field(label, value string, active bool) string {
	cursor := " "
	if active {
		cursor = ">"
	}
	return fmt.Sprintf("%s %s: %s\n", cursor, label, value)
}

func check(label string, value, active bool) string {
	cursor := " "
	if active {
		cursor = ">"
	}
	mark := " "
	if value {
		mark = "x"
	}
	return fmt.Sprintf("%s [%s] %s\n", cursor, mark, label)
}

var _ tea.Model = Model{}
