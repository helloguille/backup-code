package ui

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ops"
)

type policiesView struct {
	list    []ops.PolicyEntry
	cursor  int
	loading bool
	scanned bool
	show    bool
	asking  bool
	input   textinput.Model
	err     string
}

type policiesMsg []ops.PolicyEntry
type editedMsg struct{ err error }

func (v *policiesView) activate(m *model) tea.Cmd {
	if v.scanned || v.loading || m.cfg == nil {
		return nil
	}
	return v.scan(m)
}

func (v *policiesView) scan(m *model) tea.Cmd {
	v.loading = true
	c, parent := m.cfg, m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, time.Minute)
		defer cancel()
		return policiesMsg(ops.FindPolicies(ctx, c))
	}
}

func (v *policiesView) update(m *model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case policiesMsg:
		v.list, v.loading, v.scanned = msg, false, true
		if v.cursor >= len(v.list) {
			v.cursor = max(0, len(v.list)-1)
		}
		return nil
	case editedMsg:
		v.err = ""
		if msg.err != nil {
			v.err = msg.err.Error()
		}
		return v.scan(m)
	case tea.KeyMsg:
		if v.asking {
			switch msg.String() {
			case "esc":
				v.asking = false
				return nil
			case "enter":
				v.asking = false
				return editPolicy(cfg.ExpandHome(strings.TrimSpace(v.input.Value())))
			}
			var c tea.Cmd
			v.input, c = v.input.Update(msg)
			return c
		}
		switch msg.String() {
		case "up", "k":
			if v.cursor > 0 {
				v.cursor--
			}
		case "down", "j":
			if v.cursor < len(v.list)-1 {
				v.cursor++
			}
		case "enter", " ":
			v.show = !v.show
		case "e":
			if len(v.list) > 0 {
				return editPolicy(v.list[v.cursor].Dir)
			}
		case "n":
			v.input = textinput.New()
			v.input.Prompt = "folder › "
			v.input.Placeholder = "~/webapps/project/cache"
			v.input.Width = m.w - 16
			v.asking = true
			return v.input.Focus()
		case "r":
			return v.scan(m)
		}
	}
	return nil
}

// editPolicy opens dir/.backup.json in $EDITOR (creating it from a
// template) and checks it afterwards.
func editPolicy(dir string) tea.Cmd {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return func() tea.Msg { return editedMsg{err: os.ErrNotExist} }
	}
	file := filepath.Join(dir, cfg.PolicyFile)
	if _, err := os.Stat(file); os.IsNotExist(err) {
		_ = os.WriteFile(file, []byte(cfg.PolicyTemplate), 0o644)
	}
	ed := os.Getenv("EDITOR")
	if ed == "" {
		ed = "vi"
	}
	c := exec.Command("sh", "-c", ed+` "$1"`, "sh", file)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		if err == nil {
			_, err = cfg.LoadPolicy(dir)
		}
		return editedMsg{err: err}
	})
}

func (v *policiesView) view(m *model) string {
	var b strings.Builder
	b.WriteString("\n")
	w := m.w - 2
	switch {
	case v.loading && !v.scanned:
		b.WriteString(" " + m.spin.View() + sDim.Render(" looking for .backup.json files in your sets…") + "\n")
	case len(v.list) == 0:
		b.WriteString(" " + sDim.Render("No .backup.json files yet. Press n to add one, or ask the assistant.") + "\n")
	default:
		height := m.bodyHeight() - 6
		if v.show {
			height -= 12
		}
		start := 0
		if v.cursor >= height {
			start = v.cursor - height + 1
		}
		for i := start; i < len(v.list) && i < start+height; i++ {
			e := v.list[i]
			dirW := max(30, w/2)
			dir := leftCut(strings.Replace(e.Dir, home(), "~", 1), dirW-2)
			summary := sDim.Render(e.Policy.Summary())
			if e.Error != "" {
				summary = sFail.Render(e.Error)
			}
			line := cell(sBold.Render(dir), dirW) + cell(sAccent.Render(strings.Join(e.Sets, ",")), 14) + summary
			if i == v.cursor {
				line = sSelected.Render(cell(line, w))
			} else {
				line = cell(line, w)
			}
			b.WriteString(" " + line + "\n")
		}
		if v.show && v.cursor < len(v.list) {
			e := v.list[v.cursor]
			raw, _ := json.MarshalIndent(e.Policy, "", "  ")
			b.WriteString("\n" + sBox.Width(m.w-4).Render(sDim.Render(e.Dir+"/"+cfg.PolicyFile)+"\n"+string(raw)) + "\n")
		}
	}
	if v.err != "" {
		b.WriteString("\n " + sFail.Render(v.err) + "\n")
	}
	if v.asking {
		b.WriteString("\n " + sBold.Render("New policy in which folder?") + "\n " + v.input.View() + "\n")
		b.WriteString("\n " + help("enter", "create & edit", "esc", "cancel"))
		return b.String()
	}
	b.WriteString("\n " + help("↑↓", "select", "enter", "show", "e", "edit", "n", "new", "r", "rescan"))
	return b.String()
}

func home() string { h, _ := os.UserHomeDir(); return h }

// leftCut keeps the end of a path, which is the part that tells folders apart.
func leftCut(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return "…" + string(r[len(r)-w+1:])
}
