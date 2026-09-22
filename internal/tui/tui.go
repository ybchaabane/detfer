package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"remote-xfer/internal/store"
)

type Model struct {
	backend  Backend
	jobs     []store.Job
	selected int
	logs     string
	showLogs bool
	loading  bool
	err      error
}

func New(backend Backend) Model { return Model{backend: backend, loading: true} }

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
type refreshMsg struct{}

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
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.showLogs {
			switch msg.String() {
			case "esc", "q":
				m.showLogs = false
				return m, nil
			}
			return m, nil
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
			m.showLogs = true
			m.loading = true
			return m, m.loadLogs()
		case "c":
			m.loading = true
			return m, m.action("cancel")
		case "R":
			m.loading = true
			return m, m.action("retry")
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
	}
	return m, nil
}
func (m Model) View() string {
	var b strings.Builder
	if m.showLogs {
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
	b.WriteString("\n↑/↓: select  enter/l: logs  c: cancel  R: retry  r: refresh  q: quit\n")
	return b.String()
}

var _ tea.Model = Model{}
