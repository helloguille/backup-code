package ui

import (
	"fmt"
	"os"
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/assistant"
)

func approvalChat(t *testing.T) (*chatView, chan assistant.Decision) {
	ch := make(chan assistant.Decision, 1)
	v := &chatView{offered: map[string]bool{}}
	v.resize(100, 40)
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = "and tell Claude what to do differently"
	v.approval = &approvalMsg{Approval: assistant.Approval{Title: "Change config: add ~/Downloads to workspace",
		Detail:   "--- config.json\n+++ config.json\n@@ -3 +3,2 @@\n   \"~/Documents\",\n+  \"~/Downloads\",\n",
		Question: "Do you want to save this change to config.json?"}, answer: ch, note: in}
	return v, ch
}

func press(v *chatView, ks ...tea.KeyMsg) {
	m := &model{}
	for _, k := range ks {
		v.update(m, k)
	}
}

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestApprovalMenu(t *testing.T) {
	v, ch := approvalChat(t)
	press(v, tea.KeyMsg{Type: tea.KeyEnter})
	if d := <-ch; !d.Yes {
		t.Fatal("enter on 1 should approve")
	}
	v, ch = approvalChat(t)
	press(v, tea.KeyMsg{Type: tea.KeyDown}, runes("use ssd2"), tea.KeyMsg{Type: tea.KeyEnter})
	if d := <-ch; d.Yes || d.Note != "use ssd2" {
		t.Fatalf("got %+v", d)
	}
	v, ch = approvalChat(t)
	press(v, runes("n"))
	if os.Getenv("SHOW") != "" {
		fmt.Println(v.approval.view(90))
	}
	press(v, tea.KeyMsg{Type: tea.KeyEsc})
	if d := <-ch; d.Yes {
		t.Fatal("esc should decline")
	}
}
