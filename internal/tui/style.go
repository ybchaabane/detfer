package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/ybchaabane/detfer/internal/store"
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	mutedStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	selectedStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("4"))
	errorStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("9"))
	successStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	warningStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	runningStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	focusStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	addStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	updateStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	barFillStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	barEmptyStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	spinnerFrames = []string{"|", "/", "-", "\\"}
)

func colorEnabled() bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return true
}

func paint(style lipgloss.Style, text string) string {
	if !colorEnabled() || text == "" {
		return text
	}
	lipgloss.SetColorProfile(termenv.ANSI256)
	return style.Render(text)
}

func stateStyle(state store.State) lipgloss.Style {
	switch state {
	case store.Completed:
		return successStyle
	case store.Failed, store.AuthRequired, store.Interrupted:
		return errorStyle
	case store.Running, store.Verifying:
		return runningStyle
	case store.Authenticating, store.Submitted:
		return warningStyle
	default:
		return mutedStyle
	}
}

func progressBarPlain(percent float64, width int) string {
	if width < 4 {
		width = 4
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := int(percent / 100 * float64(width))
	if filled > width {
		filled = width
	}
	return fmt.Sprintf("[%s]", strings.Repeat("█", filled)+strings.Repeat("░", width-filled))
}

func progressBar(percent float64, width int) string {
	plain := progressBarPlain(percent, width)
	if !colorEnabled() {
		return plain
	}
	inner := []rune(plain)
	filled := 0
	for _, r := range inner[1 : len(inner)-1] {
		if r == '█' {
			filled++
		}
	}
	empty := len(inner) - 2 - filled
	return "[" + paint(barFillStyle, strings.Repeat("█", filled)) + paint(barEmptyStyle, strings.Repeat("░", empty)) + "]"
}

func spinnerFrame(frame int) string {
	return spinnerFrames[frame%len(spinnerFrames)]
}

func actionStyle(action string) lipgloss.Style {
	switch strings.ToLower(action) {
	case "add", "added":
		return addStyle
	case "update", "updated":
		return updateStyle
	default:
		return mutedStyle
	}
}

func colorTitle(line string) string {
	return paint(titleStyle, line)
}

func colorMuted(line string) string {
	return paint(mutedStyle, line)
}

func colorError(line string) string {
	return paint(errorStyle, line)
}

func colorFocus(line string) string {
	return paint(focusStyle, line)
}

func colorJobLine(line string, job store.Job, selected bool) string {
	if selected {
		return paint(selectedStyle, line)
	}
	state := string(job.State)
	if state != "" {
		line = strings.Replace(line, state, paint(stateStyle(job.State), state), 1)
	}
	if job.Progress != nil {
		plain := progressBarPlain(job.Progress.Percent, 10)
		if strings.Contains(line, plain) {
			line = strings.Replace(line, plain, progressBar(job.Progress.Percent, 10), 1)
		}
	}
	return line
}

func colorPreviewLine(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	switch {
	case strings.HasPrefix(line, "Warning:") || strings.HasPrefix(line, "Conflict:"):
		return paint(warningStyle, line)
	case strings.HasPrefix(line, "error:") || strings.HasPrefix(line, "Submit unavailable"):
		return colorError(line)
	case strings.HasPrefix(trimmed, "add ") || strings.HasPrefix(trimmed, "added "):
		return paint(addStyle, line)
	case strings.HasPrefix(trimmed, "update ") || strings.HasPrefix(trimmed, "updated "):
		return paint(updateStyle, line)
	default:
		return line
	}
}

func colorDetailLine(line string, job store.Job) string {
	switch {
	case strings.HasPrefix(line, "State:"):
		return "State:       " + paint(stateStyle(job.State), string(job.State))
	case strings.HasPrefix(line, "Error:"):
		return colorError(line)
	case strings.HasPrefix(line, "Progress:") && job.Progress != nil:
		plain := progressBarPlain(job.Progress.Percent, 16)
		if strings.Contains(line, plain) {
			return strings.Replace(line, plain, progressBar(job.Progress.Percent, 16), 1)
		}
		return line
	default:
		return line
	}
}

func colorizeLines(text string, color func(string) string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = color(line)
	}
	return strings.Join(lines, "\n")
}

func jobSummary(jobs []store.Job) string {
	var running, completed, failed int
	for _, job := range jobs {
		switch job.State {
		case store.Completed:
			completed++
		case store.Failed, store.AuthRequired, store.Interrupted:
			failed++
		case store.Cancelled:
		default:
			running++
		}
	}
	noun := "jobs"
	if len(jobs) == 1 {
		noun = "job"
	}
	return fmt.Sprintf("%d %s · %d active · %d completed · %d failed", len(jobs), noun, running, completed, failed)
}
