package ops

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/cfg"
)

// Coverage says whether a path or pattern ends up in backups.
type Coverage int

const (
	Unknown  Coverage = iota // not a path under any set, nor a known pattern
	Included                 // backed up by at least one set
	Excluded                 // inside a set, but left out by an exclude or a policy
)

// Classify decides what a path or pattern mentioned in text refers to:
// an exclude pattern from the config, or a real path judged by the same
// rules and .backup.json policies a backup applies. Relative paths are tried
// against each include folder and its parent ("shop/vendor" under ~/code).
func Classify(c *cfg.Config, s string) Coverage {
	s = strings.TrimSpace(s)
	// Words with spaces are prose, unless they are a whole path: folders
	// like "~/Desktop/Fotos 2" are judged like any other.
	whole := strings.HasPrefix(s, "~") || filepath.IsAbs(s)
	if c == nil || s == "" || strings.ContainsAny(s, "\t\n") || strings.Contains(s, " ") && !whole {
		return Unknown
	}
	for _, set := range c.Sets {
		if slices.Contains(set.Exclude, s) {
			return Excluded
		}
	}
	if slices.Contains(c.GlobalExclude, s) {
		return Excluded
	}
	var candidates []string
	switch {
	case strings.HasPrefix(s, "~") || filepath.IsAbs(s):
		candidates = []string{filepath.Clean(cfg.ExpandHome(s))}
	default:
		for _, set := range c.Sets {
			for _, root := range Includes(set) {
				candidates = append(candidates, filepath.Join(root, s), filepath.Join(filepath.Dir(root), s))
				// "backend/log" said about one project inside ~/code
				if subs, err := os.ReadDir(root); err == nil {
					for _, d := range subs {
						if d.IsDir() {
							candidates = append(candidates, filepath.Join(root, d.Name(), s))
						}
					}
				}
			}
		}
	}
	result := Unknown
	for _, p := range candidates {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		for _, name := range c.SetNames() {
			switch covered(c, name, p) {
			case Included:
				return Included
			case Excluded:
				result = Excluded
			}
		}
	}
	return result
}

// covered walks from the include root down to p, applying the rules and
// policies a backup of set would apply on the way.
func covered(c *cfg.Config, setName, p string) Coverage {
	set := c.Sets[setName]
	rules, err := Rules(c, set)
	if err != nil {
		return Unknown
	}
	// Policies may differ per storage; judge by the first target.
	storage := ""
	for st := range set.Targets {
		if storage == "" || st < storage {
			storage = st
		}
	}
	for _, root := range Includes(set) {
		rel, err := filepath.Rel(root, p)
		if err != nil || !filepath.IsLocal(rel) && rel != "." {
			continue
		}
		cur, r := root, rules
		if inner, ok, _, _ := archiver.EnterDir(root, r, storage); ok {
			r = inner
		} else {
			return Excluded
		}
		if rel == "." {
			return Included
		}
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			info, err := os.Lstat(cur)
			if err != nil {
				return Unknown
			}
			if ex, _ := r.Excluded(cur, info.IsDir(), info.Size()); ex {
				return Excluded
			}
			if info.IsDir() {
				inner, ok, _, _ := archiver.EnterDir(cur, r, storage)
				if !ok {
					return Excluded
				}
				r = inner
			}
		}
		return Included
	}
	return Unknown
}
