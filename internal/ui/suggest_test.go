package ui

import (
	"fmt"
	"os"
	"testing"

	"github.com/helloguille/backup-code/internal/cfg"
)

// The answer from the screenshot: only folders that exist, that no set
// includes or excludes, and that are not under "skip these" are offered.
func TestSuggestionsFromAnswer(t *testing.T) {
	if os.Getenv("REALCFG") == "" {
		t.Skip("uses the real config and home folder")
	}
	c, err := cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	v := &chatView{conf: func() *cfg.Config { return c }, offered: map[string]bool{}}
	text := "Here's the checklist.\n\nAlready in a set, not yet backed up:\n\n" +
		"- [ ] `~/workspace`, `~/Documents`, `~/Desktop` (set `workspace`, about 1018 MiB)\n" +
		"- [ ] `~/code` (set `projects`, 16.0 GiB before excludes)\n\n" +
		"Not in any set yet, and worth adding:\n\n" +
		"- [ ] `~/Pictures/Photos Library.photoslibrary` (5.7 GiB), unless iCloud Photos keeps full copies\n" +
		"- [ ] `~/Downloads` (1.3 GiB), for contracts, invoices and similar files\n" +
		"- [ ] Dotfiles and keys: `~/.ssh`, `~/.zshrc`, `~/.gitconfig`, `~/.config`, `~/.kube`, `~/.docker` (check which exist)\n" +
		"- [ ] `~/.duckdb` (95.5 MiB), if it holds databases you made\n\n" +
		"Skip these, since they can be reinstalled:\n\n" +
		"- Dependencies and toolchains: `~/.nvm`, `~/.cargo`, `~/.gem`\n" +
		"- Caches and app data: `~/.cache`, `~/Library/Caches`\n\n" +
		"Steps:\n\n- [ ] Run `backup-code init ssd` in a terminal\n"
	for _, o := range v.suggestions(text) {
		fmt.Printf("%-45s %s\n", o.Label, o.Detail)
	}
	if again := v.suggestions(text); len(again) != 0 {
		t.Fatalf("offered twice: %v", again)
	}
}
