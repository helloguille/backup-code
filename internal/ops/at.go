package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/filter"
)

// RulesAt gives the rules a backup of set uses when it reaches path, so a
// scan of path alone (archiver.Scan) counts exactly what the backup would:
// global and set excludes, plus the .backup.json of every folder from the
// include root down to path's parent. root is the include path holding it.
func RulesAt(c *cfg.Config, setName, path, storage string) (rules *filter.Rules, root string, err error) {
	set := c.Sets[setName]
	if set == nil {
		return nil, "", fmt.Errorf("no set %q", setName)
	}
	base, err := Rules(c, set)
	if err != nil {
		return nil, "", err
	}
	for _, r := range Includes(set) {
		rel, err := filepath.Rel(r, path)
		if err != nil || rel != "." && !filepath.IsLocal(rel) {
			continue
		}
		if rel == "." {
			return base, r, nil // Scan applies the root's own policy
		}
		cur, rules := r, base
		parts := strings.Split(rel, string(filepath.Separator))
		for _, part := range parts {
			info, err := os.Lstat(cur)
			if err != nil {
				return nil, r, err
			}
			if info.IsDir() {
				inner, ok, why, _ := archiver.EnterDir(cur, rules, storage)
				if !ok {
					return nil, r, fmt.Errorf("%s is excluded (%s)", cur, why)
				}
				rules = inner
			}
			next := filepath.Join(cur, part)
			if info, err := os.Lstat(next); err == nil {
				if ex, rule := rules.Excluded(next, info.IsDir(), info.Size()); ex {
					return nil, r, fmt.Errorf("%s is excluded by %s", next, rule)
				}
			}
			cur = next
		}
		return rules, r, nil
	}
	return nil, "", fmt.Errorf("%s is not inside set %s", path, setName)
}
