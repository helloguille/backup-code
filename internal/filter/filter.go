// Package filter decides which paths are left out of a backup.
//
// Pattern syntax is gitignore-like:
//
//	name        any file or folder called name, at any depth
//	name/       only folders called name
//	*.log       globs; ** matches across folders
//	/a/b, a/b   anchored at the include root (or at the .backup.json folder)
//	~/x/y       an absolute path
package filter

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/dustin/go-humanize"
)

type pattern struct {
	base     string // folder the pattern is relative to ("" = absolute)
	glob     string
	dirOnly  bool
	anchored bool
	src      string
	origin   string // where the pattern was written: "global", "set" or a .backup.json path
}

// Validate reports whether raw is a usable pattern.
func Validate(raw string) error {
	_, err := compile("/", raw)
	return err
}

func compile(base, raw string) (pattern, error) {
	p := pattern{base: filepath.ToSlash(base), src: raw}
	s := strings.TrimSpace(raw)
	if s == "" {
		return p, fmt.Errorf("empty exclude pattern")
	}
	if strings.HasSuffix(s, "/") {
		p.dirOnly = true
		s = strings.TrimRight(s, "/")
	}
	switch {
	case strings.HasPrefix(s, "~/"):
		p.base, p.anchored, s = "", true, filepath.ToSlash(expandHome(s))
	case strings.HasPrefix(s, "/"):
		p.anchored, s = true, strings.TrimLeft(s, "/")
	case strings.Contains(s, "/"):
		p.anchored = true
	}
	if !doublestar.ValidatePattern(s) {
		return p, fmt.Errorf("bad exclude pattern %q", raw)
	}
	p.glob = s
	return p, nil
}

func (p pattern) match(abs, name string, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	switch {
	case !p.anchored:
		if !Within(abs, p.base) {
			return false
		}
		ok, _ := doublestar.Match(p.glob, name)
		return ok
	case p.base == "":
		ok, _ := doublestar.Match(p.glob, abs)
		return ok
	default:
		rel, ok := rel(abs, p.base)
		if !ok {
			return false
		}
		m, _ := doublestar.Match(p.glob, rel)
		return m
	}
}

// Within reports whether abs is base or below it.
func Within(abs, base string) bool {
	abs, base = filepath.ToSlash(abs), filepath.ToSlash(base)
	if base == "" || abs == base {
		return true
	}
	return strings.HasPrefix(abs, strings.TrimSuffix(base, "/")+"/")
}

func rel(abs, base string) (string, bool) {
	if abs == base || !Within(abs, base) {
		return "", false
	}
	return strings.TrimPrefix(abs, strings.TrimSuffix(base, "/")+"/"), true
}

// Rules is an immutable set of excludes. Walkers derive a new Rules for a
// sub-folder with With, so sibling folders never see each other's rules.
type Rules struct {
	pats       []pattern
	maxSize    uint64
	maxOrigin  string
	noPolicies bool // .backup.json files are not read
}

// List is a group of patterns from one place (Origin), e.g. "global".
type List struct {
	Origin   string
	Patterns []string
}

// WithoutPolicies returns rules under which walkers ignore .backup.json files.
func (r *Rules) WithoutPolicies() *Rules {
	n := *r
	n.noPolicies = true
	return &n
}

// ReadsPolicies reports whether walkers apply .backup.json files.
func (r *Rules) ReadsPolicies() bool { return !r.noPolicies }

// New anchors every pattern at each of roots.
func New(roots []string, patterns ...[]string) (*Rules, error) {
	lists := make([]List, len(patterns))
	for i, p := range patterns {
		lists[i] = List{Patterns: p}
	}
	return NewLists(roots, lists...)
}

// NewLists is New with each group of patterns labelled by where it came from.
func NewLists(roots []string, lists ...List) (*Rules, error) {
	r := &Rules{}
	for _, root := range roots {
		for _, list := range lists {
			for _, raw := range list.Patterns {
				p, err := compile(root, raw)
				if err != nil {
					return nil, err
				}
				p.origin = list.Origin
				r.pats = append(r.pats, p)
			}
		}
	}
	return r, nil
}

// With adds rules that apply below dir. maxSize may be "" (unchanged).
func (r *Rules) With(dir string, excludes []string, maxSize string) (*Rules, error) {
	if len(excludes) == 0 && maxSize == "" {
		return r, nil
	}
	n := &Rules{pats: slices.Clone(r.pats), maxSize: r.maxSize, maxOrigin: r.maxOrigin, noPolicies: r.noPolicies}
	origin := filepath.Join(dir, ".backup.json")
	for _, raw := range excludes {
		p, err := compile(dir, raw)
		if err != nil {
			return nil, err
		}
		p.origin = origin
		n.pats = append(n.pats, p)
	}
	if maxSize != "" {
		v, err := humanize.ParseBytes(maxSize)
		if err != nil {
			return nil, fmt.Errorf("max_file_size %q: %w", maxSize, err)
		}
		n.maxSize, n.maxOrigin = v, origin
	}
	return n, nil
}

// Excluded reports whether abs is left out and which rule did it.
func (r *Rules) Excluded(abs string, isDir bool, size int64) (bool, string) {
	ok, rule, _ := r.Why(abs, isDir, size)
	return ok, rule
}

// Why is Excluded plus where the rule was written (see List.Origin; a
// .backup.json rule's origin is the file's path).
func (r *Rules) Why(abs string, isDir bool, size int64) (ok bool, rule, origin string) {
	name := filepath.Base(abs)
	abs = filepath.ToSlash(abs) // patterns and bases use / on every system
	for _, p := range r.pats {
		if p.match(abs, name, isDir) {
			return true, p.src, p.origin
		}
	}
	if !isDir && r.maxSize > 0 && uint64(size) > r.maxSize {
		return true, "max_file_size " + humanize.Bytes(r.maxSize), r.maxOrigin
	}
	return false, "", ""
}

func expandHome(p string) string {
	if h, err := userHome(); err == nil && (p == "~" || strings.HasPrefix(p, "~/")) {
		return filepath.Join(h, strings.TrimPrefix(p, "~"))
	}
	return p
}
