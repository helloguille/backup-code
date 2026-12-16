package ui

import (
	"fmt"
	"os"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/assistant"
)

func keys(a *askState, ks ...string) (askReply, bool) {
	for _, k := range ks {
		var m tea.KeyMsg
		switch k {
		case "up":
			m = tea.KeyMsg{Type: tea.KeyUp}
		case "down":
			m = tea.KeyMsg{Type: tea.KeyDown}
		case "enter":
			m = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			m = tea.KeyMsg{Type: tea.KeyEsc}
		case " ":
			m = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
		default:
			m = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		if r, done := a.update(m); done {
			return r, true
		}
	}
	return askReply{}, false
}

var q = assistant.Question{Text: "What should the new set include?", Multi: true, Options: []assistant.Option{
	{Label: "~/Pictures", Detail: "5.7 GiB, your Photos library; nothing of it is backed up", Checked: true},
	{Label: "~/Downloads", Detail: "1.3 GiB, contracts and invoices often end up here"},
	{Label: "~/.ssh", Detail: "keys, tiny", Checked: true},
}}

func TestAskMulti(t *testing.T) {
	a := newAsk(questionMsg{q: q})
	// untick Pictures, tick Downloads, type something else
	r, done := keys(a, " ", "down", " ", "down", "down", "~", "/", "x", "enter")
	if !done || !r.ok || fmt.Sprint(r.ans.Selected) != "[~/Downloads ~/.ssh]" || r.ans.Other != "~/x" {
		t.Fatalf("got %+v done=%v", r, done)
	}
	if _, done := keys(newAsk(questionMsg{q: q}), "esc"); !done {
		t.Fatal("esc should dismiss")
	}
}

func TestAskSingle(t *testing.T) {
	s := q
	s.Multi = false
	r, _ := keys(newAsk(questionMsg{q: s}), "down", "enter") // starts on the recommended one
	if fmt.Sprint(r.ans.Selected) != "[~/Downloads]" {
		t.Fatalf("got %+v", r)
	}
	r, _ = keys(newAsk(questionMsg{q: s}), "3")
	if fmt.Sprint(r.ans.Selected) != "[~/.ssh]" {
		t.Fatalf("digit: got %+v", r)
	}
}

func TestAskView(t *testing.T) {
	if os.Getenv("SHOW") == "" {
		t.Skip()
	}
	a := newAsk(questionMsg{q: q})
	keys(a, "down", "2")
	v := &chatView{}
	fmt.Println(a.view(v, 90))
	fmt.Println(a.help())
	fmt.Println(a.answered(a.answer()))
}
