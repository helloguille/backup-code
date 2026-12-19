package ui

import (
	"context"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/assistant"
)

// keyForm asks for a Claude API key in the Assistant tab, in place of the
// message box. The key goes from this field to the key file: it is never
// part of a message, so Claude never sees it.
type keyForm struct {
	field   textinput.Model
	busy    bool   // checking the key with the API
	problem string // why the last key was not saved
	retry   string // the question that failed for want of a key, asked again once one is saved
}

// keySavedMsg reports the key checked and saved, or why not.
type keySavedMsg struct {
	key string
	err error
}

func newKeyForm() *keyForm {
	t := textinput.New()
	t.Prompt = "› "
	t.Placeholder = "Paste your Anthropic API key (console.anthropic.com, API keys)"
	t.EchoMode = textinput.EchoPassword
	t.EchoCharacter = '•'
	t.CharLimit = 300
	t.Focus()
	return &keyForm{field: t}
}

// key handles a key; done means the form closed without a key.
func (f *keyForm) key(k tea.KeyMsg) (cmd tea.Cmd, done bool) {
	if f.busy {
		return nil, false
	}
	switch k.String() {
	case "esc":
		return nil, true
	case "enter":
		key := strings.TrimSpace(f.field.Value())
		key = strings.TrimPrefix(strings.TrimPrefix(key, "export "), "ANTHROPIC_API_KEY=")
		key = strings.Trim(key, `"'`)
		if key == "" {
			return nil, false
		}
		if strings.ContainsAny(key, " \t\r\n") { // not one key: nothing is sent anywhere
			f.problem = "that is not one key: paste only the key (sk-ant-…)"
			return nil, false
		}
		f.busy, f.problem = true, ""
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := assistant.CheckKey(ctx, key); err != nil {
				return keySavedMsg{err: err}
			}
			return keySavedMsg{key: key, err: assistant.SaveKey(key)}
		}, false
	}
	var c tea.Cmd
	f.field, c = f.field.Update(k)
	return c, false
}

// failed shows why the key was not saved and lets the user paste another.
func (f *keyForm) failed(err error) {
	f.busy, f.problem = false, err.Error()
	f.field.SetValue("")
}

func (f *keyForm) view(width int) string {
	f.field.Width = width - 6
	line := " " + f.field.View()
	switch {
	case f.busy:
		return line + "\n " + sDim.Render("checking the key…") + "\n"
	case f.problem != "":
		return line + "\n " + sFail.Render(f.problem) + "\n " + help("enter", "save", "esc", "not now")
	}
	return line + "\n " + sDim.Render("kept in "+tilde(assistant.KeyFile())+", only on this computer, never sent to Claude") +
		"\n " + help("enter", "save", "esc", "not now")
}
