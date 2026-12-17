package ui

import (
	"strings"
	"testing"

	"github.com/helloguille/backup-code/internal/cfg"
)

// A storage the answer itself adds is drawn as a storage in that answer:
// labels are fixed when the answer is complete, from the current config.
func TestLabelsFollowAChangeMadeDuringTheAnswer(t *testing.T) {
	c := &cfg.Config{Storages: map[string]*cfg.Storage{}, Sets: map[string]*cfg.Set{}}
	v := newChat(t.Context())
	v.conf = func() *cfg.Config { return c }
	v.w, v.h = 100, 30
	v.entries = append(v.entries, chatEntry{who: "you", text: "add my disk"})
	v.busy = true
	v.entries = append(v.entries, chatEntry{who: "claude", text: "I added `Extra`."})
	v.render() // streaming: Extra is not a storage yet

	c.Storages["Extra"] = &cfg.Storage{Type: "local", Path: t.TempDir()} // the approved change
	v.busy = false
	v.render() // the answer is complete

	if got := v.entries[len(v.entries)-1].kinds["Extra"]; got != "storage" {
		t.Fatalf("Extra is labelled %q, want storage", got)
	}
	if !strings.Contains(v.vp.View(), "Extra") {
		t.Fatal("not drawn")
	}
}

// Names are labelled whether the answer used backticks, bold or nothing,
// with the word storage once, and never inside a path.
func TestNamesAreLabelledHoweverWritten(t *testing.T) {
	c := &cfg.Config{
		Storages: map[string]*cfg.Storage{"Extra": {Type: "local", Path: t.TempDir()}},
		Sets:     map[string]*cfg.Set{"personal": {}},
	}
	v := newChat(t.Context())
	v.conf = func() *cfg.Config { return c }
	want := storageLabel("Extra", "storage")
	for _, text := range []string{"to `Extra`", "to **Extra**", "to Extra", "to storage `Extra`", "to storage Extra",
		"to the `Extra` storage", "to **Extra** storage", "to Extra storage"} {
		got := v.markup(text)
		got = strings.Replace(got, "the ", "", 1)
		if got != "to "+want {
			t.Errorf("%q gives %q, want %q", text, got, "to "+want)
		}
	}
	if got := v.markup("at /Volumes/Extra now"); got != "at /Volumes/Extra now" {
		t.Errorf("a path changed: %q", got)
	}
	if got := v.markup("your personal files, set personal"); got != "your personal files, set "+spanStyle("personal", "set") {
		t.Errorf("sets: %q", got)
	}
}
