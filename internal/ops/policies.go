package ops

import (
	"context"
	"os"
	"path/filepath"
	"sort"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/filter"
)

// PolicyEntry is a .backup.json found below a set's include paths.
type PolicyEntry struct {
	Dir    string      `json:"dir"`
	Sets   []string    `json:"sets"`
	Policy *cfg.Policy `json:"policy,omitempty"`
	Error  string      `json:"error,omitempty"`
}

// FindPolicies walks every set's folders (honouring excludes) and lists the
// .backup.json files. It stops at ctx's deadline.
func FindPolicies(ctx context.Context, c *cfg.Config) []PolicyEntry {
	found := map[string]*PolicyEntry{}
	for _, setName := range c.SetNames() {
		set := c.Sets[setName]
		rules, err := Rules(c, set)
		if err != nil {
			continue
		}
		for _, root := range Includes(set) {
			walkPolicies(ctx, root, rules, func(dir string, p *cfg.Policy, err error) {
				e := found[dir]
				if e == nil {
					e = &PolicyEntry{Dir: dir, Policy: p}
					if err != nil {
						e.Error = err.Error()
					}
					found[dir] = e
				}
				if len(e.Sets) == 0 || e.Sets[len(e.Sets)-1] != setName {
					e.Sets = append(e.Sets, setName)
				}
			})
		}
	}
	out := make([]PolicyEntry, 0, len(found))
	for _, e := range found {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out
}

func walkPolicies(ctx context.Context, dir string, rules *filter.Rules, fn func(string, *cfg.Policy, error)) {
	if ctx.Err() != nil {
		return
	}
	p, err := cfg.LoadPolicy(dir)
	if p != nil || err != nil {
		fn(dir, p, err)
	}
	if p != nil && p.Skip {
		return
	}
	if inner, err := p.Apply(rules, dir); err == nil {
		rules = inner
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, de := range des {
		if !de.IsDir() {
			continue
		}
		sub := filepath.Join(dir, de.Name())
		if ex, _ := rules.Excluded(sub, true, 0); ex {
			continue
		}
		walkPolicies(ctx, sub, rules, fn)
	}
}
