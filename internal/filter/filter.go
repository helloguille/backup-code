// Package filter decides which paths are left out of a backup.
//
// Patterns follow .gitignore (https://git-scm.com/docs/gitignore), with the
// include root, or the folder of a .backup.json, in place of the repository:
//
//	name        any file or folder called name, at any depth
//	name/       only folders called name
//	*.log ?  [a-z] [!a-z]   globs; * and ? never match /
//	**/x  a/**  a/**/b      any number of folders
//	/a/b, a/b   a slash at the start or in the middle anchors the pattern
//	!pattern    includes again what an earlier pattern left out; the last
//	            matching pattern wins. As in git, nothing inside a folder that
//	            is left out can be included again.
//	# text      a comment; \# and \! for names that start with them
//	trailing spaces are ignored unless escaped with \
//
// One addition: ~/x/y is an absolute path in the home folder.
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
	negate   bool // !pattern: included again
	src      string
	origin   string // where the pattern was written: "global", "set" or a .backup.json path
}

// Validate reports whether raw is a usable pattern.
func Validate(raw string) error {
	if comment(raw) && strings.TrimSpace(raw) != "" {
		return nil
	}
	_, err := compile("/", raw)
	return err
}

// comment reports whether raw is a comment or blank, which gitignore skips.
func comment(raw string) bool {
	t := strings.TrimSpace(raw)
	return t == "" || strings.HasPrefix(t, "#")
}

// trimTrailing removes trailing spaces unless the last one is escaped.
func trimTrailing(s string) string {
	for strings.HasSuffix(s, " ") && !strings.HasSuffix(s, "\\ ") {
		s = s[:len(s)-1]
	}
	return s
}

func compile(base, raw string) (pattern, error) {
	p := pattern{base: filepath.ToSlash(base), src: raw}
	s := trimTrailing(raw)
	if strings.TrimSpace(s) == "" {
		return p, fmt.Errorf("empty exclude pattern")
	}
	switch {
	case strings.HasPrefix(s, "!"):
		p.negate, s = true, s[1:]
	case strings.HasPrefix(s, `\!`), strings.HasPrefix(s, `\#`):
		s = s[1:]
	}
	if strings.HasSuffix(s, "/") {
		p.dirOnly = true
		s = strings.TrimRight(s, "/")
	}
	switch {
	case strings.HasPrefix(s, "~/"):
		p.base, p.anchored, s = "", true, filepath.ToSlash(ExpandHome(s))
	case strings.HasPrefix(s, "/"):
		p.anchored, s = true, strings.TrimLeft(s, "/")
	case strings.Contains(s, "/"):
		p.anchored = true
	}
	if s == "" || !doublestar.ValidatePattern(s) {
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
		return globMatch(p.glob, name)
	case p.base == "":
		return globMatch(p.glob, abs)
	default:
		rel, ok := rel(abs, p.base)
		return ok && globMatch(p.glob, rel)
	}
}

// globMatch is doublestar's match with gitignore's reading of a trailing
// "/**": everything inside the folder, not the folder itself.
func globMatch(glob, path string) bool {
	if dir, ok := strings.CutSuffix(glob, "/**"); ok {
		if m, _ := doublestar.Match(dir, path); m {
			return false
		}
	}
	m, _ := doublestar.Match(glob, path)
	return m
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
				if comment(raw) {
					continue
				}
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
		if comment(raw) {
			continue
		}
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
	// The last matching pattern decides, as in .gitignore: global, then the
	// set's, then .backup.json files from the outermost folder inwards.
	for i := len(r.pats) - 1; i >= 0; i-- {
		if p := r.pats[i]; p.match(abs, name, isDir) {
			if p.negate {
				break // included again
			}
			return true, p.src, p.origin
		}
	}
	if !isDir && r.maxSize > 0 && uint64(size) > r.maxSize {
		return true, "max_file_size " + humanize.Bytes(r.maxSize), r.maxOrigin
	}
	return false, "", ""
}

// ExpandHome turns a leading ~ into the home folder: ~, ~/x, and on
// Windows ~\x too. Anything else, like ~name or a ~ further in, stays.
func ExpandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !(filepath.Separator == '\\' && strings.HasPrefix(p, `~\`)) {
		return p
	}
	h, err := userHome()
	if err != nil {
		return p
	}
	return filepath.Join(h, p[1:])
}
