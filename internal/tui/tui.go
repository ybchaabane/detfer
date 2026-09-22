package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"remote-xfer/internal/store"
)

type view string

const (
	jobsView view = "jobs"
	logsView view = "logs"
	formView view = "form"
)

type Model struct {
	backend             Backend
	submitter           Submitter
	jobs                []store.Job
	selected            int
	logs                string
	view                view
	loading             bool
	err                 error
	source, destination string
	focus               int
}

func New(backend Backend) Model { return Model{backend: backend, view: jobsView, loading: true} }
func NewWithSubmitter(backend Backend, submitter Submitter) Model {
	m := New(backend)
	m.submitter = submitter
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

func (m Model) Init() tea.Cmd { return m.refresh }
func (m Model) refresh() tea.Msg {
	jobs, err := m.backend.List(context.Background())
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt.After(jobs[j].CreatedAt) })
	return jobsMsg{jobs: jobs, err: err}
}
func (m Model) action(method string) tea.Cmd {
	if len(m.jobs) == 0 {
		return nil
	}
	id := m.jobs[m.selected].ID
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
	source, destination := m.source, m.destination
	return func() tea.Msg {
		if m.submitter == nil {
			return submitMsg{err: fmt.Errorf("submission is unavailable")}
		}
		job, err := m.submitter.Submit(context.Background(), source, destination)
		return submitMsg{job: job, err: err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.view == logsView {
			if msg.String() == "esc" || msg.String() == "q" {
				m.view = jobsView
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
		case "up", "k":
			if m.selected > 0 {
				m.selected--
			}
		case "down", "j":
			if m.selected < len(m.jobs)-1 {
				m.selected++
			}
		case "enter", "l":
			m.view = logsView
			m.loading = true
			return m, m.loadLogs()
		case "c":
			m.loading = true
			return m, m.action("cancel")
		case "R":
			m.loading = true
			return m, m.action("retry")
		case "n":
			if m.submitter != nil {
				m.view = formView
				m.source = ""
				m.destination = ""
				m.focus = 0
				m.err = nil
			}
		}
	case jobsMsg:
		m.jobs = msg.jobs
		m.err = msg.err
		m.loading = false
		if m.selected >= len(m.jobs) {
			m.selected = len(m.jobs) - 1
		}
		if m.selected < 0 {
			m.selected = 0
		}
	case actionMsg:
		m.err = msg.err
		m.loading = false
		if msg.err == nil {
			for i := range m.jobs {
				if m.jobs[i].ID == msg.job.ID {
					m.jobs[i] = msg.job
				}
			}
		}
	case logsMsg:
		m.logs = msg.text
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
	}
	return m, nil
}

func (m Model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.view = jobsView
	case "tab", "down", "up":
		m.focus = 1 - m.focus
	case "backspace":
		if m.focus == 0 && len(m.source) > 0 {
			m.source = m.source[:len(m.source)-1]
		}
		if m.focus == 1 && len(m.destination) > 0 {
			m.destination = m.destination[:len(m.destination)-1]
		}
	case "enter":
		if m.focus == 0 {
			m.focus = 1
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
			} else {
				m.destination += string(msg.Runes)
			}
		}
	}
	return m, nil
}

func (m Model) View() string {
	var b strings.Builder
	if m.view == formView {
		b.WriteString("New transfer\n\n")
		b.WriteString(field("Source", m.source, m.focus == 0))
		b.WriteString(field("Destination", m.destination, m.focus == 1))
		if m.loading {
			b.WriteString("\nsubmitting...\n")
		} else {
			b.WriteString("\nenter: next/submit  tab: switch field  esc: cancel\n")
		}
		if m.err != nil {
			b.WriteString("\nerror: " + m.err.Error() + "\n")
		}
		return b.String()
	}
	if m.view == logsView {
		b.WriteString("Job logs\n\n")
		b.WriteString(m.logs)
		if m.logs == "" {
			b.WriteString("(no logs)\n")
		}
		b.WriteString("\n\nesc/q: back\n")
		if m.err != nil {
			b.WriteString("\nerror: " + m.err.Error() + "\n")
		}
		return b.String()
	}
	b.WriteString("ssh-xfer jobs\n\n")
	if m.loading {
		b.WriteString("loading...\n")
	} else if len(m.jobs) == 0 {
		b.WriteString("No jobs.\n")
	} else {
		for i, j := range m.jobs {
			cursor := " "
			if i == m.selected {
				cursor = ">"
			}
			b.WriteString(fmt.Sprintf("%s %-28s %-16s %s → %s\n", cursor, j.ID, j.State, j.Route.Source.Location, j.Route.Destination.Location))
		}
	}
	if m.err != nil {
		b.WriteString("\nerror: " + m.err.Error() + "\n")
	}
	b.WriteString("\n↑/↓: select  enter/l: logs  n: new transfer  c: cancel  R: retry  r: refresh  q: quit\n")
	return b.String()
}
func field(label, value string, active bool) string {
	cursor := " "
	if active {
		cursor = ">"
	}
	return fmt.Sprintf("%s %s: %s\n", cursor, label, value)
}

var _ tea.Model = Model{}
