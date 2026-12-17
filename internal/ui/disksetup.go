package ui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// diskSetup sets a disk's storage up from the Disks tab, as backup-code
// init does, in two steps: encrypted or not, then (encrypted) the
// password, kept in the keyring.
type diskSetup struct {
	storage   string
	none      bool // not encrypted: no password
	field     int  // 0 the choice (step 1); 1 the password, 2 again (step 2)
	pw, again textinput.Model
	busy      bool
	// addPassword: the storage is encrypted, there is no choice (a set
	// requires it, or it is switched from unencrypted); no step 1.
	addPassword bool
}

// diskDoneMsg reports a finished action of the Disks tab (setup, eject):
// done is the line the footer shows, or err.
type diskDoneMsg struct {
	done string
	err  error
}

func newDiskSetup(storage string) *diskSetup {
	mk := func() textinput.Model {
		t := textinput.New()
		t.Prompt = ""
		t.EchoMode = textinput.EchoPassword
		t.EchoCharacter = '•'
		t.CharLimit = 200
		t.Width = 32
		return t
	}
	return &diskSetup{storage: storage, pw: mk(), again: mk()}
}

// key handles a key; done means the form closed (cancelled, or started).
func (s *diskSetup) key(k tea.KeyMsg) (cmd tea.Cmd, done bool, problem string) {
	if s.busy {
		return nil, false, ""
	}
	switch k.String() {
	case "esc":
		if s.field > 0 && !s.addPassword { // back to step 1
			s.pw.SetValue("")
			s.again.SetValue("")
			return s.focus(0), false, ""
		}
		return nil, true, ""
	case "1", "2": // in a password field they are just typed
		if s.field == 0 {
			s.none = k.String() == "2"
			return nil, false, ""
		}
	case "up", "down", "tab":
		switch {
		case s.field == 0 && k.String() != "tab":
			s.none = !s.none
		case s.field == 1 && k.String() != "up":
			return s.focus(2), false, ""
		case s.field == 2 && k.String() != "down":
			return s.focus(1), false, ""
		}
		return nil, false, ""
	case "enter":
		switch {
		case s.field == 0 && s.none:
			s.busy = true
			return s.run(""), false, ""
		case s.field < 2:
			return s.focus(s.field + 1), false, ""
		}
		if err := cfg.PasswordProblem(s.pw.Value(), s.again.Value()); err != nil {
			s.pw.SetValue("")
			s.again.SetValue("")
			return s.focus(1), false, err.Error()
		}
		s.busy = true
		return s.run(s.pw.Value()), false, ""
	}
	var c tea.Cmd
	switch s.field {
	case 1:
		s.pw, c = s.pw.Update(k)
	case 2:
		s.again, c = s.again.Update(k)
	}
	return c, false, ""
}

func (s *diskSetup) focus(f int) tea.Cmd {
	s.field = f
	s.pw.Blur()
	s.again.Blur()
	switch f {
	case 1:
		return s.pw.Focus()
	case 2:
		return s.again.Focus()
	}
	return nil
}

// run makes the repository (deriving the key takes a moment) and keeps
// the password in the keyring.
func (s *diskSetup) run(pw string) tea.Cmd {
	name, none := s.storage, s.none
	return func() tea.Msg {
		c, err := cfg.Load()
		if err == nil && none {
			_, err = ops.InitOpen(context.Background(), c, name)
		} else if err == nil {
			if _, err = ops.Init(context.Background(), c, name, pw); err == nil {
				err = cfg.StorePassword(name, pw)
			}
		}
		if err == nil {
			err = ops.RecordEncrypted(name, !none)
		}
		if err != nil {
			return diskDoneMsg{err: err}
		}
		how := "with a password, kept in the keyring"
		if none {
			how = "without a password"
		}
		ops.Journal("dashboard", "storage %s set up %s", name, how)
		return diskDoneMsg{done: "✓ storage " + name + " is set up " + how}
	}
}

func (s *diskSetup) view() string {
	var b strings.Builder
	if s.field == 0 {
		cursor := 0
		if s.none {
			cursor = 1
		}
		b.WriteString(" " + sBold.Render("Set up storage "+s.storage) + "\n")
		b.WriteString(" " + choiceRow(0, cursor, "Encrypted (with password)") + "\n")
		b.WriteString(" " + choiceRow(1, cursor, "Not encrypted (no password)") + "\n")
	} else {
		b.WriteString(" " + sBold.Render("The password for storage "+s.storage) + "\n")
		b.WriteString(sDim.Render(cell("   password", 13)) + s.pw.View() + "\n")
		b.WriteString(sDim.Render(cell("   again", 13)) + s.again.View() + "\n")
		b.WriteString(sDim.Render("   kept in the keyring; keep a copy in your password manager too") + "\n")
	}
	b.WriteString("\n ")
	switch {
	case s.busy:
		b.WriteString(sDim.Render("setting up…"))
	case s.field == 0 && s.none:
		b.WriteString(help("↑↓", "choose", "enter", "set up", "esc", "cancel"))
	case s.field == 0:
		b.WriteString(help("↑↓", "choose", "enter", "next", "esc", "cancel"))
	case s.addPassword:
		b.WriteString(help("↑↓", "field", "enter", "set up", "esc", "cancel"))
	default:
		b.WriteString(help("↑↓", "field", "enter", "set up", "esc", "back"))
	}
	return b.String()
}
