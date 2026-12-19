package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// planView is the Plan tab: the config file in an editor. ctrl+s checks it
// and saves it; nothing else changes the file from here.
type planView struct {
	ed      textarea.Model // holds the text and the cursor; drawn by render
	loaded  string         // the file as last read or saved
	err     string         // what is wrong with the text, checked as it is typed
	errRow  int            // the line of the problem (-1: unknown)
	errCol  int            // its column (-1: the whole line)
	check   string         // the text err was computed for
	top     int            // first line on screen
	w, h    int
	ready   bool
	editing bool // keys go to the text; esc leaves, enter comes back
}

func newPlanView() planView {
	ed := textarea.New()
	ed.ShowLineNumbers = true
	ed.Prompt = ""
	ed.CharLimit = 0
	ed.MaxHeight = 0
	ed.FocusedStyle.CursorLine = lipgloss.NewStyle().Background(cAccentBg)
	ed.FocusedStyle.LineNumber = sDim
	ed.FocusedStyle.CursorLineNumber = sAccent
	ed.BlurredStyle.LineNumber = sDim
	return planView{ed: ed}
}

func (v *planView) resize(w, h int) {
	v.w, v.h = w-2, max(h-3, 3)
	v.ed.SetWidth(1 << 14) // no wrapping: render scrolls long lines sideways
	v.ed.SetHeight(v.h)
}

// validate checks the text as backup-code reads a config, once per change.
func (v *planView) validate() {
	text := v.ed.Value()
	if text == v.check && v.ready {
		return
	}
	v.check, v.err, v.errRow, v.errCol = text, "", -1, -1
	if _, err := cfg.Parse([]byte(text)); err != nil {
		v.err = strings.TrimPrefix(err.Error(), "config: ")
		v.err = strings.Replace(v.err, "invalid config:\n  ", "", 1) // one line: problems apart with " | "
		v.err = strings.ReplaceAll(v.err, "\n  ", " | ")
		if off := jsonOffset(err); off >= 0 && off <= len(text) {
			before := text[:off]
			v.errRow = strings.Count(before, "\n")
			v.errCol = len([]rune(before[strings.LastIndex(before, "\n")+1:])) - 1
		} else {
			v.errRow = errorLine(text, v.err)
		}
		if v.errRow >= 0 {
			v.err = fmt.Sprintf("line %d: %s", v.errRow+1, v.err)
		}
	}
}

func (v *planView) modified() bool { return v.ready && v.ed.Value() != v.loaded }

// activate (re)reads the file, unless there are unsaved changes.
func (v *planView) activate() tea.Cmd {
	if !v.modified() {
		b, err := os.ReadFile(cfg.Path())
		switch {
		case errors.Is(err, os.ErrNotExist):
			b = []byte(cfg.Example)
		case err != nil:
			v.err = err.Error()
		}
		v.loaded = string(b)
		v.ed.SetValue(v.loaded)
		if errors.Is(err, os.ErrNotExist) {
			v.loaded = "" // the example is not saved until ctrl+s
		}
		for v.ed.Line() > 0 { // start at the top
			v.ed.CursorUp()
		}
		v.ed.CursorStart()
		v.ready = true
	}
	v.editing = true
	return v.ed.Focus()
}

func (v *planView) update(m *model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		if !v.editing {
			if k.String() == "enter" || k.String() == "e" {
				v.editing = true
				return v.ed.Focus()
			}
			if k.String() == "ctrl+s" {
				v.save(m)
			}
			return nil
		}
		switch k.String() {
		case "esc":
			v.editing = false
			v.ed.Blur()
			return nil
		case "tab":
			v.ed.InsertString("  ")
			v.validate()
			return nil
		case "ctrl+s":
			v.save(m)
			return nil
		case "ctrl+r":
			v.ed.SetValue(v.loaded)
			v.validate()
			m.flash = "back to the saved file"
			return nil
		}
	}
	var c tea.Cmd
	v.ed, c = v.ed.Update(msg)
	v.validate()
	return c
}

// save checks the text as backup-code reads a config, then writes it as typed.
func (v *planView) save(m *model) {
	text := v.ed.Value()
	if text == v.loaded {
		m.flash = "no changes"
		return
	}
	if v.validate(); v.err != "" {
		m.flash = sFail.Render("✗ not saved: fix the problem first")
		return
	}
	p := cfg.Path()
	// Never over a change made meanwhile (the assistant, the Disks tab, an
	// editor): this text was written from an older file.
	if now, err := os.ReadFile(p); err == nil && string(now) != v.loaded {
		v.err = "the config file changed since it was opened here: copy your edits, leave the tab and come back to load it again"
		m.flash = sFail.Render("✗ not saved: the file changed meanwhile")
		return
	}
	if err := cfg.WriteConfigFile([]byte(text)); err != nil {
		v.err = err.Error()
		return
	}
	v.loaded = text
	ops.Journal("dashboard", "config saved in the Plan tab")
	m.reload()
	m.flash = sOK.Render("✓ saved " + tilde(p))
}

// jsonOffset is the byte offset of a JSON error, or -1.
func jsonOffset(err error) int {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	var xe *cfg.ExtraTextError
	switch {
	case errors.As(err, &xe):
		return int(xe.Offset)
	case errors.As(err, &se):
		return int(se.Offset)
	case errors.As(err, &te):
		return int(te.Offset)
	}
	return -1
}

func (v *planView) view(m *model) string {
	v.validate()
	var b strings.Builder
	title := sBold.Render(tilde(cfg.Path()))
	if v.modified() {
		title += "  " + sWarn.Render("● not saved")
	}
	b.WriteString(" " + title + "\n")
	b.WriteString(v.render() + "\n")
	if v.err != "" {
		b.WriteString(" " + sFail.Render("✗ "+v.err))
	} else {
		keys := []string{"ctrl+s", "save", "ctrl+r", "undo all changes"}
		if !v.editing {
			keys = []string{"enter", "edit", "ctrl+s", "save"}
		}
		b.WriteString(" " + sOK.Render("✓ valid") + "   " + help(keys...))
	}
	return b.String()
}

// render draws the visible lines: numbers, JSON colours, the cursor, and
// the problem marked; the view follows the cursor down and sideways.
func (v *planView) render() string {
	lines := strings.Split(v.ed.Value(), "\n")
	row, col := v.ed.Line(), v.ed.LineInfo().CharOffset
	h := max(v.h, 1)
	if row < v.top {
		v.top = row
	}
	if row >= v.top+h {
		v.top = row - h + 1
	}
	numW := len(fmt.Sprint(len(lines))) + 1
	textW := max(v.w-numW-2, 10)
	left := max(0, col-textW+4)
	var out []string
	for i := v.top; i < min(v.top+h, len(lines)); i++ {
		num := fmt.Sprintf("%*d ", numW, i+1)
		switch {
		case i == v.errRow:
			num = sFail.Render(num)
		case i == row:
			num = sAccent.Render(num)
		default:
			num = sDim.Render(num)
		}
		c, ec := -1, -1
		if i == row && v.editing { // no cursor outside the editor
			c = col
		}
		if i == v.errRow {
			ec = v.errCol
		}
		out = append(out, " "+num+" "+renderJSONLine([]rune(lines[i]), left, textW, c, ec))
	}
	for len(out) < h {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}
