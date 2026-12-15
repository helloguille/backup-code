package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The selected path row carries the selection background in every cell.
func TestSelectedRowHighlighted(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	lipgloss.SetHasDarkBackground(true)
	out := listTable(100, 30, []string{"", "PATH", "SIZE", "FILES"}, [][]string{
		{"", "~/.ssh", "32.8 KiB", "12"},
		{"", "▌ ~/.zshrc", "41 B", "1"},
	}, sOK)
	lines := strings.Split(out, "\n")
	sel := lines[2]
	if !strings.Contains(sel, "48;2;59;48;102") { // cAccentBg dark #3B3166
		t.Fatalf("selected row has no background:\n%q", sel)
	}
	if strings.Contains(lines[1], "48;2;59;48;102") {
		t.Fatal("unselected row is highlighted")
	}
	if os.Getenv("SHOW") != "" {
		println(out)
	}
}
