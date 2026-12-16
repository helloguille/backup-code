package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// knownFolders maps folder names to their paths: every include path of
// every set and the folders directly inside it ("shop" → ~/code/shop).
// Names that point to two places are left out: they would mislead.
func knownFolders(c *cfg.Config) map[string]string {
	out := map[string]string{}
	bad := map[string]bool{}
	add := func(p string) {
		name := strings.ToLower(filepath.Base(p))
		if len(name) < 3 || strings.HasPrefix(name, ".") {
			return
		}
		if prev, ok := out[name]; ok && prev != p {
			bad[name] = true
		}
		out[name] = p
	}
	if c == nil {
		return out
	}
	for _, set := range c.Sets {
		for _, root := range ops.Includes(set) {
			add(root)
			des, _ := os.ReadDir(root)
			for _, d := range des {
				if d.IsDir() {
					add(filepath.Join(root, d.Name()))
				}
			}
		}
	}
	for n := range bad {
		delete(out, n)
	}
	return out
}

var wordRe = regexp.MustCompile("`[^`]*`|[A-Za-z0-9][A-Za-z0-9_.-]*[A-Za-z0-9]")

// addPaths makes sure a folder the answer names is never ambiguous: after
// the first mention of a known folder whose path the answer does not give,
// it adds the path: "The Shop project" → "The Shop project (~/code/shop)".
// A lowercase word counts only before "project", "folder" or "directory",
// so ordinary words are left alone.
func addPaths(c *cfg.Config, text string) string {
	known := knownFolders(c)
	done := map[string]bool{}
	var b strings.Builder
	last := 0
	for _, loc := range wordRe.FindAllStringIndex(text, -1) {
		w := text[loc[0]:loc[1]]
		if strings.HasPrefix(w, "`") {
			continue
		}
		p, ok := known[strings.ToLower(w)]
		if !ok || done[p] {
			continue
		}
		short := tilde(p)
		if strings.Contains(text, short) || strings.Contains(text, p) {
			done[p] = true
			continue
		}
		end := loc[1]
		rest := strings.ToLower(text[end:])
		noun := ""
		for _, n := range []string{" project", " folder", " directory"} {
			if strings.HasPrefix(rest, n) {
				noun = n
			}
		}
		if w == strings.ToLower(w) && noun == "" {
			continue // a plain word, not clearly the folder
		}
		end += len(noun)
		if strings.HasPrefix(text[end:], " (") {
			continue
		}
		b.WriteString(text[last:end])
		b.WriteString(" (`" + short + "`)")
		last = end
		done[p] = true
	}
	b.WriteString(text[last:])
	return b.String()
}
