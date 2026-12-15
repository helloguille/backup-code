package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	cAccent   = lipgloss.AdaptiveColor{Light: "#5B3FD1", Dark: "#B4A1FF"}
	cText     = lipgloss.AdaptiveColor{Light: "#1F1F28", Dark: "#E6E6EE"}
	cDim      = lipgloss.AdaptiveColor{Light: "#8A8AA0", Dark: "#6E6E86"}
	cFaint    = lipgloss.AdaptiveColor{Light: "#D8D8E4", Dark: "#2E2E3C"}
	cOK       = lipgloss.AdaptiveColor{Light: "#1E8E5A", Dark: "#6FD3A0"}
	cWarn     = lipgloss.AdaptiveColor{Light: "#B26B00", Dark: "#F2C26B"}
	cFail     = lipgloss.AdaptiveColor{Light: "#C42B4B", Dark: "#FF7A93"}
	cAccentBg = lipgloss.AdaptiveColor{Light: "#E4DDFF", Dark: "#3B3166"} // selected row

	sTitle    = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
	sTab      = lipgloss.NewStyle().Foreground(cDim).Padding(0, 1)
	sTabOn    = lipgloss.NewStyle().Foreground(cText).Bold(true).Padding(0, 1).Underline(true)
	sDim      = lipgloss.NewStyle().Foreground(cDim)
	sText     = lipgloss.NewStyle().Foreground(cText)
	sBold     = lipgloss.NewStyle().Foreground(cText).Bold(true)
	sAccent   = lipgloss.NewStyle().Foreground(cAccent)
	sOK       = lipgloss.NewStyle().Foreground(cOK)
	sWarn     = lipgloss.NewStyle().Foreground(cWarn)
	sFail     = lipgloss.NewStyle().Foreground(cFail)
	sCode     = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#0b6e99", Dark: "#7dcfff"})
	sHeader   = lipgloss.NewStyle().Foreground(cDim).Bold(true)
	sSelected = lipgloss.NewStyle().Background(cFaint)
	sKey      = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	sBox      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFaint).Padding(0, 1)
	sApprove  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(0, 1)
)

func healthDot(h health) string {
	switch h {
	case healthOK:
		return sOK.Render("●")
	case healthDue:
		return sAccent.Render("●")
	case healthWarn:
		return sWarn.Render("●")
	case healthFail:
		return sFail.Render("●")
	}
	return sDim.Render("○")
}

// help renders "key action · key action".
func help(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, sKey.Render(pairs[i])+" "+sDim.Render(pairs[i+1]))
	}
	return strings.Join(parts, sDim.Render("  |  "))
}

// cell pads or cuts s to width w (display width).
func cell(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) > w {
		return ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-lipgloss.Width(s))
}

// colorDiff colours a unified diff.
func colorDiff(d string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(d, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			b.WriteString(sDim.Render(line))
		case strings.HasPrefix(line, "+"):
			b.WriteString(sOK.Render(line))
		case strings.HasPrefix(line, "-"):
			b.WriteString(sFail.Render(line))
		case strings.HasPrefix(line, "@@"):
			b.WriteString(sAccent.Render(line))
		default:
			b.WriteString(sDim.Render(line))
		}
		b.WriteByte('\n')
	}
	return b.String()
}
