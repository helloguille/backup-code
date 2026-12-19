package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// A checklist is offered only for a list the answer introduces as not
// backed up yet; a list that answers a question (what the next run holds)
// offers nothing, and a folder with a space in its name inside a set is
// known to be in it.
func TestSuggestionsOnlyWhenProposed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses slash paths")
	}
	root := t.TempDir()
	in, spaced, out := filepath.Join(root, "in"), filepath.Join(root, "in", "Fotos 2"), filepath.Join(root, "out there")
	for _, d := range []string{spaced, out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := &cfg.Config{Storages: map[string]*cfg.Storage{"st": {Type: "local", Path: filepath.Join(root, "repo")}},
		Sets: map[string]*cfg.Set{"s": {Include: []string{in}, Targets: map[string]*cfg.Target{"st": {Schedule: "manual"}}}}}
	if got := ops.Classify(c, spaced); got != ops.Included {
		t.Fatalf("a folder with a space inside a set: coverage %v, want included", got)
	}
	newView := func() *chatView {
		return &chatView{conf: func() *cfg.Config { return c }, offered: map[string]bool{}}
	}
	answer := "When the storage is connected, the hourly check starts the due runs:\n\n" +
		"- set s: the largest parts are `" + spaced + "` and `" + out + "`\n"
	if got := newView().suggestions(answer); len(got) != 0 {
		t.Errorf("an answer to a question offered a checklist: %v", got)
	}
	proposal := "Not in any set yet, and worth adding:\n\n- `" + spaced + "` (in the set already)\n- `" + out + "` (1 GiB)\n\n" +
		"Skip these, since they can be reinstalled:\n\n- `" + out + "`\n"
	got := newView().suggestions(proposal)
	if len(got) != 1 || got[0].Label != out {
		t.Errorf("a proposal offered %v, want only %s", got, out)
	}
}
