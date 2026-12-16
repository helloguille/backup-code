package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/ops"
)

// logView is the Log tab: backup-code's journal, newest at the bottom, from the
// hourly job ("auto"), the command line ("cli") and this dashboard.
type logView struct {
	vp       viewport.Model
	ready    bool
	dirty    bool // new lines were written: read again when shown
	err      error
	entries  int
	hideIdle bool
}

func (l *logView) load(m *model) {
	h := max(m.bodyHeight()-5, 5)
	if !l.ready {
		l.vp = viewport.New(m.w-2, h)
		l.ready = true
	}
	l.vp.Width, l.vp.Height = m.w-2, h
	ops.SeedJournal(m.state) // the first time: the history backup-code already records
	entries, err := ops.ReadJournal(2000)
	l.err, l.dirty = err, false
	var b strings.Builder
	day := ""
	shown := 0
	for _, e := range entries {
		if l.hideIdle && e.Text == "nothing due" {
			continue
		}
		shown++
		if d := e.At.Format("Mon 2006-01-02"); d != day { // a line per day
			if day != "" {
				b.WriteString("\n")
			}
			day = d
			b.WriteString(sDim.Render(d) + " " + sFaint.Render(strings.Repeat("─", max(m.w-len(d)-6, 4))) + "\n")
		}
		text := e.Text
		low := strings.ToLower(text)
		switch {
		case strings.Contains(low, "failed") || strings.Contains(low, "error"):
			text = sFail.Render(text)
		case strings.Contains(low, ": done") || strings.HasPrefix(low, "ok:") || strings.Contains(low, " ok"):
			text = sOK.Render(text)
		case text == "nothing due":
			text = sDim.Render(text)
		}
		fmt.Fprintf(&b, "%s  %s  %s\n", sDim.Render(e.At.Format("15:04:05")), sDim.Render(cell(e.Source, 9)), text)
	}
	l.entries = shown
	l.vp.SetContent(strings.TrimRight(b.String(), "\n"))
	l.vp.GotoBottom()
}

func (l *logView) update(m *model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "r":
			l.load(m)
			return nil
		case "i":
			l.hideIdle = !l.hideIdle
			l.load(m)
			return nil
		}
	}
	if _, ok := msg.(tea.WindowSizeMsg); ok {
		l.load(m)
		return nil
	}
	var c tea.Cmd
	l.vp, c = l.vp.Update(msg)
	return c
}

func (l *logView) view(m *model) string {
	if !l.ready || l.dirty {
		l.load(m)
	}
	var b strings.Builder
	b.WriteString("\n " + sDim.Render("everything backup-code did here: the hourly job (auto), commands (cli), this dashboard, and earlier records (history) | ") + sDim.Render(tilde(ops.JournalPath())) + "\n\n")
	switch {
	case l.err != nil:
		b.WriteString(" " + sFail.Render(l.err.Error()))
	case l.entries == 0:
		b.WriteString(" " + sDim.Render("nothing yet: the next backup, check or restore is written here"))
	default:
		b.WriteString(indent(l.vp.View(), " "))
	}
	idle := "hide idle checks"
	if l.hideIdle {
		idle = "show idle checks"
	}
	b.WriteString("\n\n " + help("↑↓", "scroll", "i", idle, "r", "refresh"))
	_ = time.Now
	return b.String()
}
