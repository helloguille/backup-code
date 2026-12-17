package ui

import (
	"os"
	"testing"

	"github.com/helloguille/backup-code/internal/cfg"
)

func TestNoForcedQuestion(t *testing.T) {
	if os.Getenv("REALCFG") == "" {
		t.Skip()
	}
	c, _ := cfg.Load()
	v := &chatView{offered: map[string]bool{}}
	v.conf = func() *cfg.Config { return c }
	answer := "Your Shop files are backed up to the `archive` storage. That storage is on the external disk labelled `/Volumes/Archive`, in a folder named `backup-code`. It lives in `~/Downloads` too."
	if got := v.suggestions(answer); len(got) != 0 {
		t.Fatalf("a factual answer offered %v", got)
	}
	list := "Not in any set yet:\n- `/Volumes/Archive`: the backup disk\n- `~/Downloads`: installers and files"
	got := v.suggestions(list)
	if len(got) != 1 || got[0].Label != "~/Downloads" {
		t.Fatalf("want only ~/Downloads, got %v", got)
	}
}
