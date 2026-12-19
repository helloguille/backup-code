package ui

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// setScan is what a backup of one set would contain right now, measured in
// the background with the same rules and policies a backup applies.
type setScan struct {
	key     string // the set's config when scanned; a change triggers a rescan
	gen     int    // which scan this is; late results of a replaced one are dropped
	running bool
	cancel  context.CancelFunc
	started time.Time

	at        time.Time
	took      time.Duration
	roots     []archiver.DirSize // each include folder
	files     int64
	bytes     int64
	largest   []archiver.DirSize // biggest folders inside
	excluded  []leftOut
	exclCount int64
	truncated bool
}

// leftOut is an excluded path with its size. partial: the folder was too
// big to finish measuring in time, so bytes is a lower bound.
type leftOut struct {
	archiver.Excluded
	bytes   int64
	files   int64
	partial bool
}

type scanDoneMsg struct {
	set  string
	scan *setScan
}

func setKey(c *cfg.Config, name string) string {
	b, _ := json.Marshal([]any{c.Sets[name], c.GlobalExclude})
	return string(b)
}

// policyStorage is the storage whose view of .backup.json policies is shown.
func policyStorage(set *cfg.Set) string {
	s := ""
	if set == nil { // renamed or removed meanwhile
		return s
	}
	for st := range set.Targets {
		if s == "" || st < s {
			s = st
		}
	}
	return s
}

// scanSets starts scans for sets that are new or changed (all with force).
func (m *model) scanSets(force bool) tea.Cmd {
	if m.cfg == nil {
		return nil
	}
	if m.scans == nil {
		m.scans = map[string]*setScan{}
	}
	var cmds []tea.Cmd
	for name := range m.scans {
		if m.cfg.Sets[name] == nil {
			if s := m.scans[name]; s.cancel != nil {
				s.cancel()
			}
			delete(m.scans, name)
		}
	}
	for _, name := range m.cfg.SetNames() {
		key := setKey(m.cfg, name)
		old := m.scans[name]
		if old != nil && !force && old.key == key {
			continue
		}
		if old != nil && old.cancel != nil {
			old.cancel()
		}
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
		m.scanGen++
		gen := m.scanGen
		next := &setScan{key: key, gen: gen, running: true, cancel: cancel, started: time.Now()}
		if old != nil { // keep showing the previous numbers meanwhile
			next.at, next.took, next.roots, next.files, next.bytes = old.at, old.took, old.roots, old.files, old.bytes
			next.largest, next.excluded, next.exclCount, next.truncated = old.largest, old.excluded, old.exclCount, old.truncated
		}
		m.scans[name] = next
		c, set, nm := m.cfg, m.cfg.Sets[name], name
		cmds = append(cmds, func() tea.Msg {
			defer cancel()
			s := runScan(ctx, c, set)
			s.key, s.gen = key, gen
			return scanDoneMsg{set: nm, scan: s}
		})
	}
	return tea.Batch(cmds...)
}

func runScan(ctx context.Context, c *cfg.Config, set *cfg.Set) *setScan {
	start := time.Now()
	s := &setScan{}
	rules, err := ops.Rules(c, set)
	if err != nil {
		return s
	}
	storage := policyStorage(set)
	var excl []archiver.Excluded
	for _, root := range ops.Includes(set) {
		r := archiver.Scan(ctx, []string{root}, rules, storage)
		s.roots = append(s.roots, archiver.DirSize{Path: root, Bytes: r.Bytes, Files: r.Files})
		s.files += r.Files
		s.bytes += r.Bytes
		s.exclCount += r.ExcludedCount
		s.truncated = s.truncated || r.Truncated
		s.largest = append(s.largest, r.Folders...)
		excl = append(excl, r.Excluded...)
	}
	sort.Slice(s.largest, func(i, j int) bool { return s.largest[i].Bytes > s.largest[j].Bytes })
	s.excluded = measure(ctx, excl, 30*time.Second)
	s.at, s.took = time.Now(), time.Since(start)
	return s
}

// measure sizes excluded folders (a backup never reads them, so the scan
// does not either) within a time budget, biggest first.
func measure(ctx context.Context, excl []archiver.Excluded, budget time.Duration) []leftOut {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	out := make([]leftOut, len(excl))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, e := range excl {
		out[i] = leftOut{Excluded: e, bytes: e.Size, files: 1}
		if !e.IsDir {
			continue
		}
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var n, files int64
			err := filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err == nil && d.Type().IsRegular() {
					files++
					if info, err := d.Info(); err == nil {
						n += info.Size()
					}
				}
				return nil
			})
			out[i].bytes, out[i].files, out[i].partial = n, files, err != nil
		}(i, e.Path)
	}
	wg.Wait()
	for i := range out {
		if out[i].partial {
			if full, ok := fullSizes.get(out[i].Path); ok { // counted to the end before
				out[i].bytes, out[i].files, out[i].partial = full.bytes, full.files, false
			} else {
				go measureFully(out[i].Path)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].bytes > out[j].bytes })
	return out
}

// tilde shortens a path under the home folder.
func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + filepath.ToSlash(p[len(home):])
	}
	return p
}

// shared holds finished scans for the assistant, which runs outside the
// Bubble Tea loop.
var shared struct {
	sync.Mutex
	scans map[string]*setScan
}

func publishScan(set string, s *setScan) {
	shared.Lock()
	defer shared.Unlock()
	if shared.scans == nil {
		shared.scans = map[string]*setScan{}
	}
	shared.scans[set] = s
}

// scanForAssistant is the assistant's Scan hook: the latest scan of set if
// it was made with the same config, as a compact summary.
func scanForAssistant(c *cfg.Config, set string) any {
	shared.Lock()
	s := shared.scans[set]
	shared.Unlock()
	if s == nil || s.at.IsZero() || c.Sets[set] == nil || s.key != setKey(c, set) {
		return nil
	}
	type item struct {
		Path  string `json:"path"`
		Size  string `json:"size"`
		Files int64  `json:"files,omitempty"`
		Rule  string `json:"excluded_by,omitempty"`
		From  string `json:"rule_from,omitempty"` // global config, set config, or a .backup.json
	}
	var folders, left []item
	for _, d := range s.largest[:min(len(s.largest), 15)] {
		folders = append(folders, item{Path: tilde(d.Path), Size: ops.HumanBytes(d.Bytes), Files: d.Files})
	}
	for _, e := range s.excluded[:min(len(s.excluded), 15)] {
		size := ops.HumanBytes(e.bytes)
		if e.partial {
			size = "at least " + size
		}
		from := e.Origin
		switch from {
		case "global":
			from = "global_exclude in config.json"
		case "set":
			from = "this set's exclude in config.json"
		default:
			from = tilde(from)
		}
		left = append(left, item{Path: tilde(e.Path), Size: size, Files: e.files, Rule: e.Reason, From: from})
	}
	var roots []item
	for _, d := range s.roots {
		roots = append(roots, item{Path: tilde(d.Path), Size: ops.HumanBytes(d.Bytes), Files: d.Files})
	}
	return map[string]any{
		"scanned_at":       s.at.Local().Format("15:04"),
		"policies_for":     policyStorage(c.Sets[set]),
		"backs_up":         ops.HumanBytes(s.bytes),
		"files":            s.files,
		"include_folders":  roots,
		"top_folders":      folders,
		"left_out_count":   s.exclCount,
		"biggest_left_out": left,
		"stopped_early":    s.truncated,
	}
}

// Folders too big to count within the scan's budget are counted to the end
// in the background, one at a time, and the result replaces the "≥" figure.
// Counts are kept for an hour, so later scans show them at once.
type fullSize struct {
	bytes, files int64
	at           time.Time
}

type sizeCache struct {
	sync.Mutex
	m       map[string]fullSize
	running map[string]bool
}

var fullSizes = &sizeCache{m: map[string]fullSize{}, running: map[string]bool{}}

func (c *sizeCache) get(p string) (fullSize, bool) {
	c.Lock()
	defer c.Unlock()
	f, ok := c.m[p]
	return f, ok && time.Since(f.at) < time.Hour
}

var fullSem = make(chan struct{}, 1)

// sizeDoneMsg carries a folder's complete size to the dashboard.
type sizeDoneMsg struct {
	path         string
	bytes, files int64
}

func measureFully(p string) {
	fullSizes.Lock()
	if fullSizes.running[p] {
		fullSizes.Unlock()
		return
	}
	fullSizes.running[p] = true
	fullSizes.Unlock()
	defer func() { fullSizes.Lock(); delete(fullSizes.running, p); fullSizes.Unlock() }()
	fullSem <- struct{}{}
	defer func() { <-fullSem }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var n, files int64
	err := filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && d.Type().IsRegular() {
			files++
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	fullSizes.Lock()
	fullSizes.m[p] = fullSize{bytes: n, files: files, at: time.Now()}
	fullSizes.Unlock()
	send(sizeDoneMsg{path: p, bytes: n, files: files})
}
