package board

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mgreau/zen/internal/ui"
)

var (
	cyan       = lipgloss.Color("14")
	background = lipgloss.Color("0")
	red        = lipgloss.Color("9")
	green      = lipgloss.Color("10")
	yellow     = lipgloss.Color("11")
	grey       = lipgloss.Color("245")

	titleStyle     = lipgloss.NewStyle().Bold(true).Foreground(cyan)
	dimStyle       = lipgloss.NewStyle().Foreground(grey)
	errorStyle     = lipgloss.NewStyle().Foreground(red)
	warningStyle   = lipgloss.NewStyle().Foreground(yellow)
	statusMsgStyle = lipgloss.NewStyle().Foreground(green)
	footerStyle    = lipgloss.NewStyle().Foreground(grey)

	sectionActiveStyle   = lipgloss.NewStyle().Bold(true).Foreground(cyan)
	sectionInactiveStyle = lipgloss.NewStyle().Bold(true).Foreground(grey)

	pickerSelectedStyle = lipgloss.NewStyle().Bold(true).Foreground(cyan)

	summaryBoxStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cyan).Padding(0, 1)
)

func sectionStyle(focused bool) lipgloss.Style {
	if focused {
		return sectionActiveStyle
	}
	return sectionInactiveStyle
}

func (m Model) View() string {
	if m.quitting {
		return ""
	}

	var b strings.Builder

	b.WriteString(titleStyle.Render("zen board"))
	b.WriteString("  ")
	b.WriteString(dimStyle.Render(m.headerStatus()))
	b.WriteString("\n\n")

	b.WriteString(sectionStyle(m.focus == FocusMyPRs).Render(fmt.Sprintf("MY PULL REQUESTS (%d)", len(m.myRows))))
	b.WriteString("\n")
	b.WriteString(m.myTable.View())
	b.WriteString("\n\n")

	b.WriteString(sectionStyle(m.focus == FocusReview).Render(fmt.Sprintf("NEEDS YOUR REVIEW (%d)", len(m.reviewRows))))
	b.WriteString("\n")
	b.WriteString(m.reviewTable.View())
	b.WriteString("\n\n")

	if m.summaryOpen {
		b.WriteString(m.renderSummaryPanel())
		b.WriteString("\n\n")
	}

	switch {
	case m.picker != nil:
		b.WriteString(m.picker.view())
		b.WriteString("\n")
	case m.err != nil:
		b.WriteString(errorStyle.Render("Error: " + m.err.Error()))
		b.WriteString("\n")
	case m.statusMsg != "":
		b.WriteString(statusMsgStyle.Render(m.statusMsg))
		b.WriteString("\n")
	case m.warning != nil:
		b.WriteString(warningStyle.Render("Warning: " + m.warning.Error()))
		b.WriteString("\n")
	}

	b.WriteString(footerStyle.Render(m.footer()))

	return b.String()
}

// footer is the key help line. The picker has its own keys; V is listed
// only when review_command makes it do something.
func (m Model) footer() string {
	if m.picker != nil {
		return "←/→ choose · enter keep/next · esc cancel"
	}
	if m.cfg != nil && m.cfg.ReviewCommand != "" {
		return "↑/↓ move · tab switch table · enter/o open in browser · v review · V review with choices · s summary · r refresh · q quit"
	}
	return "↑/↓ move · tab switch table · enter/o open in browser · v review · s summary · r refresh · q quit"
}

func (m Model) headerStatus() string {
	if m.loading {
		return "refreshing…"
	}
	if m.lastUpdated.IsZero() {
		return ""
	}
	return fmt.Sprintf("updated %s ago", ui.FormatDuration(int(time.Since(m.lastUpdated).Seconds())))
}

// renderSummaryPanel draws the on-demand PR description panel opened by 's'.
func (m Model) renderSummaryPanel() string {
	if !m.summaryOpen {
		return ""
	}

	var body string
	switch {
	case m.summaryLoading:
		body = dimStyle.Render("Loading description…")
	case m.summaryErr != nil:
		body = errorStyle.Render("Error: " + m.summaryErr.Error())
	case len(m.summaryLines) == 0:
		body = dimStyle.Render("(no description)")
	default:
		body = strings.Join(m.summaryLines, "\n")
	}

	title := titleStyle.Render("Summary " + m.summaryTitle)
	width := m.width - 4
	if width < 20 {
		width = 20
	}
	return summaryBoxStyle.Width(width).Render(title + "\n" + body)
}
