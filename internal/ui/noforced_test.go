package ui

import (
	"os"
	"testing"

	"github.com/helloguille/bak/internal/cfg"
)

func TestNoForcedQuestion(t *testing.T) {
	if os.Getenv("REALCFG") == "" {
		t.Skip()
	}
	c, _ := cfg.Load()
	v := &chatView{offered: map[string]bool{}}
	v.cfg = c
	answer := "Your PMS files are backed up to the `2022-timemachine` storage. That storage is on the external disk labelled `/Volumes/2022_TimeMachine`, in a folder named `bak`. It lives in `~/Downloads` too."
	if got := v.suggestions(answer); len(got) != 0 {
		t.Fatalf("a factual answer offered %v", got)
	}
	list := "Not in any set yet:\n- `/Volumes/2022_TimeMachine`: the backup disk\n- `~/Downloads`: installers and files"
	got := v.suggestions(list)
	if len(got) != 1 || got[0].Label != "~/Downloads" {
		t.Fatalf("want only ~/Downloads, got %v", got)
	}
}
