package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ybchaabane/detfer/internal/engine/rsync"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
	"github.com/ybchaabane/detfer/internal/termtext"
)

const formFields = 9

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

	allJobs     []store.Job
	jobs        []store.Job
	selected    int
	listOffset  int
	selectJobID string
	filter      string

	logs          string
	preview       protocol.TransferPreview
	previewOffset int
	scroll        int
	height        int
	width         int
	confirmAction string
	confirmJobID  string
	view          view
	loading       bool
	frame         int
	err           error

	source, destination string
	exclude, bwlimit    string
	options             protocol.TransferSpec
	focus               int
}

func New(backend Backend) Model {
	return Model{backend: backend, view: jobsView, loading: true, filter: "all"}
}

func NewWithTransferer(backend Backend, transfer Transferer, locations []string) Model {
	m := New(backend)
	m.transfer = transfer
	m.locations = append([]string(nil), locations...)
	sort.Strings(m.locations)
	return m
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
type spinnerMsg struct{}

func (m Model) Init() tea.Cmd { return tea.Batch(m.refresh, tick(), spinnerTick()) }

func tick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func spinnerTick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return spinnerMsg{} })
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

func (m Model) previewTransfer() tea.Cmd {
	source, destination, options := m.source, m.destination, m.options
	options.DryRun = true
	return func() tea.Msg {
		if m.transfer == nil {
			return previewMsg{err: fmt.Errorf("transfer preview is unavailable")}
		}
		preview, err := m.transfer.Preview(context.Background(), source, destination, options)
		return previewMsg{preview: preview, err: err}
	}
}

func (m Model) submitPreview() tea.Cmd {
	source, destination, options := m.source, m.destination, m.options
	options.DryRun = false
	return func() tea.Msg {
		job, err := m.transfer.Submit(context.Background(), source, destination, options)
		return submitMsg{job: job, err: err}
	}
}

func (m Model) previewBlockReason() string {
	if m.preview.ExitCode != 0 {
		return "dry run failed; edit the transfer and preview again"
	}
	if !m.preview.Complete {
		return "preview is incomplete; edit the transfer and preview again"
	}
	if m.preview.DestinationConflict {
		return "destination exists; enable overwrite and preview again"
	}
	expires, err := time.Parse(time.RFC3339, m.preview.ExpiresAt)
	if err != nil || !time.Now().Before(expires) {
		return "preview expired; run it again before submitting"
	}
	return ""
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
		m.width = msg.Width
		m.ensureSelectedVisible()
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.view == confirmView {
			switch msg.String() {
			case "y", "Y":
				action := m.confirmAction
				if action == "submit" {
					m.view = previewView
					if reason := m.previewBlockReason(); reason != "" {
						m.err = fmt.Errorf("%s", reason)
						return m, nil
					}
					m.err = nil
					m.loading = true
					return m, m.submitPreview()
				}
				m.view = jobsView
				m.loading = true
				return m, m.action(action, m.confirmJobID)
			case "n", "N", "esc", "q":
				if m.confirmAction == "submit" {
					m.view = previewView
				} else {
					m.view = jobsView
				}
			}
			return m, nil
		}
		if m.view == logsView || m.view == previewView || m.view == detailView {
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
				m.scroll = min(m.scroll+1, m.scrollLimit())
				return m, nil
			case "pgdown", "pagedown":
				if m.scroll < m.scrollLimit() {
					m.scroll = min(m.scroll+m.visibleLines(), m.scrollLimit())
					return m, nil
				}
				if m.view == previewView && m.preview.NextOffset > 0 {
					m.loading = true
					return m, func() tea.Msg { return m.loadPreviewPage(m.preview.NextOffset) }
				}
				return m, nil
			case "pgup", "pageup":
				if m.scroll > 0 {
					m.scroll = max(0, m.scroll-m.visibleLines())
					return m, nil
				}
				if m.view == previewView && m.previewOffset > 0 {
					m.loading = true
					offset := m.previewOffset - protocol.PreviewPageSize
					if offset < 0 {
						offset = 0
					}
					return m, func() tea.Msg { return m.loadPreviewPage(offset) }
				}
				return m, nil
			}
		}
		if m.view == previewView {
			if m.loading {
				return m, nil
			}
			switch msg.String() {
			case "s":
				if reason := m.previewBlockReason(); reason != "" {
					m.err = fmt.Errorf("%s", reason)
					return m, nil
				}
				m.err = nil
				m.confirmAction = "submit"
				m.view = confirmView
			case "p":
				m.err = nil
				m.loading = true
				return m, m.previewTransfer()
			case "esc", "e":
				m.view = formView
				m.scroll = 0
			case "q":
				m.view = jobsView
				m.scroll = 0
			}
			return m, nil
		}
		if m.view == logsView || m.view == detailView {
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
			m.ensureSelectedVisible()
		case "down", "j":
			if m.selected < len(m.jobs)-1 {
				m.selected++
			}
			m.ensureSelectedVisible()
		case "pgup", "pageup":
			m.selected = max(0, m.selected-m.jobsVisibleLines())
			m.ensureSelectedVisible()
		case "pgdown", "pagedown":
			m.selected = min(len(m.jobs)-1, m.selected+m.jobsVisibleLines())
			if m.selected < 0 {
				m.selected = 0
			}
			m.ensureSelectedVisible()
		case "enter", "d":
			if len(m.jobs) > 0 {
				m.view = detailView
				m.scroll = 0
			}
		case "l":
			if len(m.jobs) > 0 {
				m.view = logsView
				m.scroll = 0
				m.loading = true
				return m, m.loadLogs()
			}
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
				m.loading = false
				m.source = ""
				m.destination = ""
				m.exclude = ""
				m.bwlimit = ""
				m.options = protocol.TransferSpec{DryRun: true}
				m.focus = 0
				m.err = nil
			}
		}
	case jobsMsg:
		selectedID := m.selectJobID
		if selectedID == "" && len(m.jobs) > 0 && m.selected < len(m.jobs) {
			selectedID = m.jobs[m.selected].ID
		}
		m.allJobs = msg.jobs
		m.applyFilter()
		for i, job := range m.jobs {
			if job.ID == selectedID {
				m.selected = i
				m.selectJobID = ""
				break
			}
		}
		m.ensureSelectedVisible()
		if m.view == jobsView || m.view == detailView {
			m.err = msg.err
			m.loading = false
		}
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
		if m.view != logsView {
			return m, nil
		}
		follow := m.logs == "" || m.scroll >= m.scrollLimit()
		m.logs = safeTerminalText(msg.text)
		if follow {
			m.scroll = m.scrollLimit()
		}
		m.err = msg.err
		m.loading = false
	case submitMsg:
		m.loading = false
		m.err = msg.err
		if msg.err == nil {
			m.view = jobsView
			m.filter = "all"
			m.selectJobID = msg.job.ID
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
		if m.view == logsView && !m.loading && len(m.jobs) > 0 {
			m.loading = true
			return m, tea.Batch(m.loadLogs(), tick())
		}
		return m, tick()
	case spinnerMsg:
		m.frame++
		return m, spinnerTick()
	}
	return m, nil
}
func (m Model) visibleLines() int {
	if m.height <= 0 {
		return 20
	}
	reserved := 5
	if m.view == previewView {
		reserved = 12
		if m.preview.NextOffset > 0 {
			reserved++
		}
		if m.previewOffset > 0 {
			reserved++
		}
	}
	if m.err != nil {
		reserved += 2
	}
	return max(1, m.height-reserved)
}

func (m Model) previewContent() string {
	status := "incomplete"
	if m.preview.Complete {
		status = "complete"
	}
	lines := []string{
		"Source:      " + safeTerminalText(m.preview.Source),
		"Destination: " + safeTerminalText(m.preview.Destination),
		fmt.Sprintf("Exists:      %t", m.preview.DestinationExists),
		fmt.Sprintf("Exit code:   %d", m.preview.ExitCode),
		fmt.Sprintf("Changes:     %d added, %d updated, %d metadata", m.preview.Counts.Added, m.preview.Counts.Updated, m.preview.Counts.Metadata),
		"Preview:     " + status,
	}
	if m.preview.SpaceKnown {
		lines = append(lines, fmt.Sprintf("Source size: %d bytes", m.preview.SourceBytes), fmt.Sprintf("Free space:  %d bytes", m.preview.DestFreeBytes))
		if m.preview.SourceBytes > m.preview.DestFreeBytes {
			lines = append(lines, "Warning: destination free space is smaller than the source size")
		}
	}
	if m.preview.DestinationConflict {
		lines = append(lines, "Conflict: destination exists; enable overwrite to submit")
	}
	lines = append(lines, "")
	for _, change := range m.preview.Changes {
		lines = append(lines, fmt.Sprintf("%-9s %q (%s)", safeTerminalText(change.Action), safeTerminalText(change.DestinationPath), safeTerminalText(change.Itemize)))
	}
	if m.preview.Stderr != "" {
		lines = append(lines, "[stderr]")
		lines = append(lines, strings.Split(strings.TrimSuffix(previewDiagnostic(m.preview.Stderr), "\n"), "\n")...)
	}
	if len(m.preview.Changes) == 0 {
		lines = append(lines, "(no changes)")
	}
	return m.wrapLines(strings.Join(lines, "\n"))
}

func (m Model) wrapLines(content string) string {
	if m.width <= 0 {
		return content
	}
	limit := max(1, m.width-1)
	var result []string
	for _, line := range strings.Split(content, "\n") {
		runes := []rune(line)
		if len(runes) == 0 {
			result = append(result, "")
			continue
		}
		for first := true; len(runes) > 0; first = false {
			prefix := ""
			if !first {
				prefix = "  "
			}
			count := min(len(runes), max(1, limit-len(prefix)))
			result = append(result, prefix+string(runes[:count]))
			runes = runes[count:]
		}
	}
	return strings.Join(result, "\n")
}

func previewDiagnostic(raw string) string {
	const maxBytes = 8 * 1024
	if len(raw) > maxBytes {
		raw = raw[:2048] + "\n… preview diagnostic shortened for the TUI …\n" + raw[len(raw)-4096:]
	}
	return safeTerminalText(raw)
}

func safeTerminalText(raw string) string { return termtext.Safe(raw) }

func (m Model) scrollLimit() int {
	content := m.wrapLines(m.logs)
	if m.view == previewView {
		content = m.previewContent()
	} else if m.view == detailView {
		content = m.detailContent()
	}
	return max(0, len(strings.Split(content, "\n"))-m.visibleLines())
}

func (m Model) detailContent() string {
	if len(m.jobs) == 0 {
		return ""
	}
	job := m.jobs[m.selected]
	lines := []string{
		"ID:          " + safeTerminalText(job.ID),
		"State:       " + string(job.State),
		"Executor:    " + safeTerminalText(job.Executor),
		"Source:      " + safeTerminalText(job.Spec.Source),
		"Destination: " + safeTerminalText(job.Spec.Destination),
	}
	if job.Progress != nil {
		lines = append(lines, fmt.Sprintf("Progress:    %s %.1f%% (%d/%d bytes)", progressBarPlain(job.Progress.Percent, 16), job.Progress.Percent, job.Progress.BytesTransferred, job.Progress.TotalBytes))
	}
	if job.Verification != nil {
		lines = append(lines, fmt.Sprintf("Verified:    %d files, %d directories, %d symlinks (%s)", job.Verification.Files, job.Verification.Directories, job.Verification.Symlinks, job.Verification.Algorithm))
	}
	if job.Error != "" {
		lines = append(lines, "Error:       "+safeTerminalText(job.Error))
	}
	return m.wrapLines(strings.Join(lines, "\n"))
}
func (m Model) visible(text string) string {
	lines := strings.Split(text, "\n")
	start := m.scroll
	if start > len(lines)-m.visibleLines() {
		start = max(0, len(lines)-m.visibleLines())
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

func (m Model) jobsVisibleLines() int {
	if m.height <= 0 {
		return max(1, len(m.jobs))
	}
	reserved := 5
	if m.err != nil {
		reserved += 2
	}
	return max(1, m.height-reserved)
}

func (m *Model) ensureSelectedVisible() {
	visible := m.jobsVisibleLines()
	if m.selected < m.listOffset {
		m.listOffset = m.selected
	}
	if m.selected >= m.listOffset+visible {
		m.listOffset = m.selected - visible + 1
	}
	m.listOffset = min(max(0, m.listOffset), max(0, len(m.jobs)-visible))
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
	m.ensureSelectedVisible()
}

func (m Model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.loading {
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.view = jobsView
	case "tab":
		if m.completeLocation() {
			return m, nil
		}
		m.focus = (m.focus + 1) % formFields
	case "down":
		m.focus = (m.focus + 1) % formFields
	case "up":
		m.focus = (m.focus + formFields - 1) % formFields
	case "backspace":
		m.editText(func(value string) string {
			if value == "" {
				return value
			}
			_, width := utf8.DecodeLastRuneInString(value)
			return value[:len(value)-width]
		})
	case "space", " ":
		if m.textFocus() {
			m.editText(func(value string) string { return value + " " })
		} else {
			m.toggleOption()
		}
	case "enter":
		if m.textFocus() && m.focus < formFields-1 {
			m.focus++
		} else if !m.textFocus() && m.focus < formFields-1 {
			m.toggleOption()
			m.focus++
		} else if m.source == "" || m.destination == "" {
			m.err = fmt.Errorf("source and destination are required")
		} else if err := m.applyFormFlags(); err != nil {
			m.err = err
		} else {
			m.err = nil
			m.loading = true
			return m, m.previewTransfer()
		}
	default:
		if len(msg.Runes) > 0 && m.textFocus() {
			m.editText(func(value string) string { return value + string(msg.Runes) })
		}
	}
	return m, nil
}

func (m Model) textFocus() bool {
	return m.focus == 0 || m.focus == 1 || m.focus == 7 || m.focus == 8
}

func (m *Model) editText(edit func(string) string) {
	switch m.focus {
	case 0:
		m.source = edit(m.source)
	case 1:
		m.destination = edit(m.destination)
	case 7:
		m.exclude = edit(m.exclude)
	case 8:
		m.bwlimit = edit(m.bwlimit)
	}
}

func (m *Model) completeLocation() bool {
	if m.focus != 0 && m.focus != 1 {
		return false
	}
	current := m.source
	if m.focus == 1 {
		current = m.destination
	}
	completed := completeLocation(current, m.locations)
	if completed == current {
		return false
	}
	if m.focus == 0 {
		m.source = completed
	} else {
		m.destination = completed
	}
	return true
}

func completeLocation(value string, locations []string) string {
	if strings.Contains(value, ":") {
		return value
	}
	var matches []string
	for _, location := range locations {
		if strings.HasPrefix(location, value) {
			matches = append(matches, location)
		}
	}
	if len(matches) == 0 {
		return value
	}
	prefix := matches[0]
	for _, match := range matches[1:] {
		for !strings.HasPrefix(match, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	if len(matches) == 1 {
		return matches[0] + ":"
	}
	if prefix == value {
		return value
	}
	return prefix
}

func (m *Model) applyFormFlags() error {
	var exclude []string
	for _, part := range strings.Split(m.exclude, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			exclude = append(exclude, part)
		}
	}
	if err := rsync.ValidateFlags(exclude, strings.TrimSpace(m.bwlimit)); err != nil {
		return err
	}
	m.options.Exclude = exclude
	m.options.BWLimit = strings.TrimSpace(m.bwlimit)
	return nil
}

func (m *Model) toggleOption() {
	switch m.focus {
	case 2:
		m.options.Overwrite = !m.options.Overwrite
	case 3:
		m.options.Contents = !m.options.Contents
	case 4:
		m.options.Verify = !m.options.Verify
	case 5:
		m.options.Compress = !m.options.Compress
	case 6:
		m.options.Checksum = !m.options.Checksum
	}
}

func (m Model) View() string {
	var b strings.Builder
	if m.view == formView {
		b.WriteString("New transfer\n\n")
		if len(m.locations) > 0 {
			b.WriteString("Locations: " + safeTerminalText(strings.Join(m.locations, ", ")) + "\n\n")
		}
		b.WriteString(field("Source", safeTerminalText(m.source), m.focus == 0))
		b.WriteString(field("Destination", safeTerminalText(m.destination), m.focus == 1))
		b.WriteString(check("Overwrite", m.options.Overwrite, m.focus == 2))
		b.WriteString(check("Contents", m.options.Contents, m.focus == 3))
		b.WriteString(check("Verify SHA-256", m.options.Verify, m.focus == 4))
		b.WriteString(check("Compress", m.options.Compress, m.focus == 5))
		b.WriteString(check("Checksum", m.options.Checksum, m.focus == 6))
		b.WriteString(field("Exclude", safeTerminalText(m.exclude), m.focus == 7))
		b.WriteString(field("Bandwidth limit", safeTerminalText(m.bwlimit), m.focus == 8))
		if m.loading {
			b.WriteString("\n" + spinnerFrame(m.frame) + " working...\n")
		} else {
			b.WriteString("\nenter: next/preview  tab: complete location or next  space: toggle  esc: cancel\n")
		}
		if m.err != nil {
			b.WriteString("\nerror: " + safeTerminalText(m.err.Error()) + "\n")
		}
		return colorizeLines(m.wrapLines(b.String()), func(line string) string {
			switch {
			case line == "New transfer":
				return colorTitle(line)
			case strings.HasPrefix(line, ">"):
				return colorFocus(line)
			case strings.HasPrefix(line, "error:"):
				return colorError(line)
			case strings.Contains(line, "working...") || strings.HasPrefix(line, "enter:"):
				return colorMuted(line)
			default:
				return line
			}
		})
	}
	if m.view == previewView {
		b.WriteString("Transfer preview\n\n")
		b.WriteString(m.visible(m.previewContent()))
		if m.preview.NextOffset > 0 {
			b.WriteString("\nMore changes: PageDown")
		}
		if m.previewOffset > 0 {
			b.WriteString("\nPrevious changes: PageUp")
		}
		if m.err != nil {
			b.WriteString("\n" + fitLine("error: "+safeTerminalText(m.err.Error()), m.width))
		}
		if m.loading {
			b.WriteString("\n" + spinnerFrame(m.frame) + " working...")
		} else if reason := m.previewBlockReason(); reason != "" {
			b.WriteString("\n" + fitLine("Submit unavailable: "+reason, m.width))
		} else {
			b.WriteString("\nSource and destination are rechecked at submission and again before rsync starts.")
		}
		b.WriteString("\n\n" + fitLine("↑/↓ PgUp/PgDn: scroll/pages  s: submit  p: preview again", m.width) + "\n")
		b.WriteString(fitLine("e/Esc: edit  q: jobs", m.width) + "\n")
		return colorizeLines(b.String(), func(line string) string {
			if line == "Transfer preview" {
				return colorTitle(line)
			}
			if strings.HasPrefix(line, "↑/") || strings.HasPrefix(line, "e/Esc:") || strings.HasPrefix(line, "More changes:") || strings.HasPrefix(line, "Previous changes:") || strings.Contains(line, "working...") {
				return colorMuted(line)
			}
			return colorPreviewLine(line)
		})
	}
	if m.view == logsView {
		b.WriteString("Job logs\n\n")
		b.WriteString(m.visible(m.wrapLines(m.logs)))
		if m.logs == "" {
			b.WriteString("(no logs)\n")
		}
		b.WriteString("\n\n↑/↓, PageUp/PageDown: scroll  logs refresh automatically  esc/q: back\n")
		if m.err != nil {
			b.WriteString("\nerror: " + safeTerminalText(m.err.Error()) + "\n")
		}
		return colorizeLines(b.String(), func(line string) string {
			switch {
			case line == "Job logs":
				return colorTitle(line)
			case strings.HasPrefix(line, "error:"):
				return colorError(line)
			case strings.HasPrefix(line, "↑/") || line == "(no logs)":
				return colorMuted(line)
			default:
				return line
			}
		})
	}
	if m.view == confirmView {
		if m.confirmAction == "submit" {
			plain := m.wrapLines(fmt.Sprintf("Submit this transfer? (y/N)\n\nSource:      %s\nDestination: %s\nOverwrite:   %t\nContents:    %t\nVerify:      %t\nCompress:    %t\nChecksum:    %t\nExclude:     %s\nBWLimit:     %s\n", safeTerminalText(m.preview.Source), safeTerminalText(m.preview.Destination), m.options.Overwrite, m.options.Contents, m.options.Verify, m.options.Compress, m.options.Checksum, safeTerminalText(strings.Join(m.options.Exclude, ", ")), safeTerminalText(m.options.BWLimit)))
			return colorizeLines(plain, func(line string) string {
				if strings.HasPrefix(line, "Submit this transfer?") {
					return paint(warningStyle, line)
				}
				return line
			})
		}
		return paint(warningStyle, fmt.Sprintf("%s %s? (y/N)\n", strings.ToUpper(m.confirmAction), m.confirmJobID))
	}
	if m.view == detailView && len(m.jobs) > 0 {
		job := m.jobs[m.selected]
		b.WriteString("Job details\n\n")
		b.WriteString(m.visible(m.detailContent()))
		b.WriteString("\n\n↑/↓ PgUp/PgDn: scroll  esc/q: back\n")
		return colorizeLines(b.String(), func(line string) string {
			if line == "Job details" {
				return colorTitle(line)
			}
			if strings.HasPrefix(line, "↑/") {
				return colorMuted(line)
			}
			return colorDetailLine(line, job)
		})
	}
	header := "detfer jobs [filter: " + m.filter + "]"
	if len(m.jobs) > m.jobsVisibleLines() {
		start := min(m.listOffset, len(m.jobs)-m.jobsVisibleLines())
		header += fmt.Sprintf(" [%d-%d/%d]", start+1, start+m.jobsVisibleLines(), len(m.jobs))
	}
	if m.loading {
		header += " [" + spinnerFrame(m.frame) + " refreshing]"
	}
	if len(m.allJobs) > 0 {
		header += "  " + jobSummary(m.allJobs)
	}
	b.WriteString(colorTitle(fitLine(header, m.width)))
	b.WriteString("\n\n")
	if m.loading && len(m.jobs) == 0 {
		b.WriteString(spinnerFrame(m.frame) + " loading...\n")
	} else if len(m.jobs) == 0 {
		b.WriteString("No jobs.\n")
	} else {
		start := min(m.listOffset, max(0, len(m.jobs)-m.jobsVisibleLines()))
		end := min(len(m.jobs), start+m.jobsVisibleLines())
		for i := start; i < end; i++ {
			job := m.jobs[i]
			cursor := " "
			if i == m.selected {
				cursor = ">"
			}
			progress := ""
			if job.Progress != nil {
				progress = " " + progressBarPlain(job.Progress.Percent, 10) + fmt.Sprintf(" %5.1f%%", job.Progress.Percent)
			}
			line := fmt.Sprintf("%s %-28s %-14s%s %s → %s", cursor, safeTerminalText(job.ID), job.State, progress, safeTerminalText(job.Route.Source.Location), safeTerminalText(job.Route.Destination.Location))
			b.WriteString(colorJobLine(fitLine(line, m.width), job, i == m.selected))
			b.WriteByte('\n')
		}
	}
	if m.err != nil {
		b.WriteString("\n" + colorError(fitLine("error: "+safeTerminalText(m.err.Error()), m.width)) + "\n")
	}
	b.WriteString("\n" + colorMuted(fitLine("↑/↓ PgUp/PgDn: select  enter/d: details  l: logs  n: new  f: filter", m.width)) + "\n")
	b.WriteString(colorMuted(fitLine("c: cancel  R: retry  r: refresh  q: quit", m.width)) + "\n")
	return b.String()
}

func fitLine(line string, width int) string {
	if width <= 0 {
		return line
	}
	runes := []rune(line)
	if len(runes) < width {
		return line
	}
	if width == 1 {
		return "…"
	}
	return string(runes[:width-2]) + "…"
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
