package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/dustin/go-humanize"

	"github.com/helloguille/bak/internal/archiver"
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/filter"
	"github.com/helloguille/bak/internal/ops"
)

// A path report: everything about one folder of a set, as a backup sees it.
// The Overview tab nests them: set list → set (its include paths) → report →
// report of a sub-folder…; esc or ← goes back one level.
type pathReport struct {
	set, path, root string
	at              time.Time
	took            time.Duration
	err             error
	res             *archiver.ScanResult
	kids            []archiver.DirSize // sub-folders, alphabetical
	excluded        []leftOut          // inside it, biggest first
	policy          *cfg.Policy        // its own .backup.json
	cursor          int                // selected row: sub-folders, then excluded items
	exclShown       int                // excluded rows on screen, set by reportView
	excl            *leftOut           // set when the path itself is excluded
}

type reportMsg struct{ r *pathReport }

func (r *pathReport) loading() bool { return r.res == nil && r.err == nil }

// scanReport measures path with the rules a backup of set uses there.
func scanReport(ctx context.Context, c *cfg.Config, setName, path string) tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		r := &pathReport{set: setName, path: path}
		storage := policyStorage(c.Sets[setName])
		rules, root, err := ops.RulesAt(c, setName, path, storage)
		r.root = root
		if err != nil {
			r.err = err
			return reportMsg{r}
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		r.res = archiver.Scan(ctx, []string{path}, rules, storage)
		r.kids = append(r.kids, r.res.Folders...)
		sort.Slice(r.kids, func(i, j int) bool {
			return strings.ToLower(filepath.Base(r.kids[i].Path)) < strings.ToLower(filepath.Base(r.kids[j].Path))
		})
		r.excluded = measure(ctx, r.res.Excluded, 20*time.Second)
		r.policy, _ = cfg.LoadPolicy(path)
		r.at, r.took = time.Now(), time.Since(start)
		return reportMsg{r}
	}
}

// scanExcluded measures an excluded path as it is on disk: what it holds,
// though none of it is backed up.
func scanExcluded(ctx context.Context, c *cfg.Config, setName string, e leftOut) tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		r := &pathReport{set: setName, path: e.Path, excl: &e}
		if !e.IsDir {
			r.res = &archiver.ScanResult{Files: e.files, Bytes: e.bytes}
		} else {
			none, _ := filter.New(nil)
			ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			r.res = archiver.Scan(ctx, []string{e.Path}, none, policyStorage(c.Sets[setName]))
			r.kids = append(r.kids, r.res.Folders...)
			sort.Slice(r.kids, func(i, j int) bool {
				return strings.ToLower(filepath.Base(r.kids[i].Path)) < strings.ToLower(filepath.Base(r.kids[j].Path))
			})
		}
		r.at, r.took = time.Now(), time.Since(start)
		return reportMsg{r}
	}
}

// openExcluded pushes a report for an excluded path.
func (v *statusView) openExcluded(m *model, e leftOut) tea.Cmd {
	r := &pathReport{set: v.setName(m), path: e.Path, excl: &e}
	v.stack = append(v.stack, r)
	return scanExcluded(m.ctx, m.cfg, r.set, e)
}

// openReport pushes a report for path and starts measuring it.
func (v *statusView) openReport(m *model, path string) tea.Cmd {
	r := &pathReport{set: v.setName(m), path: path}
	v.stack = append(v.stack, r)
	return scanReport(m.ctx, m.cfg, r.set, path)
}

func (v *statusView) setName(m *model) string {
	rows := Rows(m.cfg, m.state, time.Now())
	if v.cursor < len(rows) {
		return rows[v.cursor].Set
	}
	return ""
}

// reportKey handles keys while a report is open.
func (v *statusView) reportKey(m *model, k string) tea.Cmd {
	r := v.stack[len(v.stack)-1]
	switch k {
	case "esc", "left", "h", "backspace":
		v.stack = v.stack[:len(v.stack)-1]
	case "up", "k":
		r.cursor = max(r.cursor-1, 0)
	case "down", "j":
		r.cursor = min(r.cursor+1, max(len(r.kids)+r.exclShown-1, 0))
	case "enter", "right", "l", "e":
		switch j := r.cursor - len(r.kids); {
		case j < 0 && r.excl != nil: // inside an excluded folder everything is left out by the same rule
			k := r.kids[r.cursor]
			e := *r.excl
			e.Path, e.IsDir, e.bytes, e.files, e.partial = k.Path, true, k.Bytes, k.Files, false
			return v.openExcluded(m, e)
		case j < 0:
			return v.openReport(m, r.kids[r.cursor].Path)
		case j < len(r.excluded):
			return v.openExcluded(m, r.excluded[j])
		}
	case "r":
		v.stack = v.stack[:len(v.stack)-1]
		if r.excl != nil {
			return v.openExcluded(m, *r.excl)
		}
		return v.openReport(m, r.path)
	case "p":
		if r.excl != nil {
			return editRule(r.excl.Origin)
		}
		if j := r.cursor - len(r.kids); j >= 0 && j < len(r.excluded) {
			return editRule(r.excluded[j].Origin)
		}
		return editPolicy(r.path) // rescanned when the editor closes
	}
	return nil
}

// gotReport files a finished scan under the report that asked for it.
func (v *statusView) gotReport(msg reportMsg) {
	for i, r := range v.stack {
		if r.path == msg.r.path && r.set == msg.r.set && r.loading() {
			msg.r.cursor = r.cursor
			v.stack[i] = msg.r
		}
	}
}

func (v *statusView) reportView(m *model) string {
	r := v.stack[len(v.stack)-1]
	w := m.w - 8
	var lines []string
	add := func(k, val string) { lines = append(lines, sDim.Render(cell(k, 14))+val) }

	// breadcrumb: set › include › sub › sub
	crumbs := []string{sDim.Render("set ") + sKey.Render(r.set)}
	for _, s := range v.stack {
		name := tilde(s.path)
		if len(crumbs) > 1 {
			name = filepath.Base(s.path)
		}
		crumbs = append(crumbs, sBold.Render(name))
	}
	head := strings.Join(crumbs, sDim.Render("  ›  "))
	if !r.loading() && !r.at.IsZero() {
		head += sDim.Render(fmt.Sprintf("   scanned %s in %s", r.at.Local().Format("15:04"), r.took.Round(time.Second)))
	}
	lines = append(lines, head, "")
	add("path", r.path)

	set := m.cfg.Sets[r.set]
	switch {
	case r.excl != nil:
		add("included", sFail.Render("no")+sDim.Render(": excluded by ")+r.excl.Reason+sDim.Render(", written in ")+ruleWhere(r.excl.Origin, r.set))
	case r.err != nil:
		add("status", sFail.Render(r.err.Error()))
	case r.root == r.path:
		add("included", sOK.Render("yes")+sDim.Render(": an include path of set "+r.set))
	default:
		add("included", sOK.Render("yes")+sDim.Render(": inside "+tilde(r.root)+", an include path of set "+r.set))
	}
	if r.loading() {
		lines = append(lines, "", m.spin.View()+" scanning"+sDim.Render(": what a backup takes from here, with your excludes and .backup.json policies…"))
		return sBox.Width(m.w-4).Render(strings.Join(lines, "\n")) + "\n " + v.reportHelp()
	}
	if r.res == nil {
		return sBox.Width(m.w-4).Render(strings.Join(lines, "\n")) + "\n " + v.reportHelp()
	}
	total := fmt.Sprintf("%s in %s files, %s folders", sBold.Render(ops.HumanBytes(r.res.Bytes)),
		humanize.Comma(r.res.Files), humanize.Comma(max(r.res.Dirs-1, 0)))
	if r.res.Truncated {
		total += sWarn.Render("  (stopped early: at least this much)")
	}
	if r.excl != nil {
		add("left out", total)
	} else {
		add("backs up", total)
	}
	if r.excl != nil {
		if r.excl.Origin == "" {
			add("rule", sDim.Render("built into bak, cannot be edited"))
		} else {
			add("rule", sDim.Render("to back it up after all, press p and remove the rule"))
		}
	} else if r.policy != nil {
		add("policy", sCode.Render(cfg.PolicyFile)+sDim.Render(" here: ")+r.policy.Summary())
	} else {
		add("policy", sDim.Render("no "+cfg.PolicyFile+" here; press p to add rules for this folder"))
	}
	if set != nil && r.excl == nil {
		if run := lastRun(m, r.set); run != "" {
			add("last backup", run)
		}
	}

	// Room left for the two lists.
	room := m.bodyHeight() - len(lines) - 9
	exclRows := min(len(r.excluded), max(room/3, 3))
	kidRows := max(room-exclRows, 3)

	// Sub-folders, alphabetical, with a window that follows the cursor.
	var sub [][]string
	var kb, kf int64
	for _, k := range r.kids {
		kb, kf = kb+k.Bytes, kf+k.Files
	}
	start := 0
	if r.cursor >= kidRows {
		start = r.cursor - kidRows + 1
	}
	end := min(len(r.kids), start+kidRows)
	if start > 0 {
		sub = append(sub, []string{"", fmt.Sprintf("↑ %d more", start), "", ""})
	}
	for i := start; i < end; i++ {
		k := r.kids[i]
		name := "  " + filepath.Base(k.Path) + "/"
		if i == r.cursor {
			name = "▌ " + filepath.Base(k.Path) + "/"
		}
		sub = append(sub, []string{"", name, ops.HumanBytes(k.Bytes), humanize.Comma(k.Files)})
	}
	if end < len(r.kids) {
		sub = append(sub, []string{"", fmt.Sprintf("↓ %d more", len(r.kids)-end), "", ""})
	}
	if own := r.res.Files - kf; own > 0 {
		sub = append(sub, []string{"", "(files directly in it)", ops.HumanBytes(r.res.Bytes - kb), humanize.Comma(own)})
	}
	pathW := 30
	for _, k := range r.kids {
		pathW = max(pathW, len([]rune(filepath.Base(k.Path)))+1)
	}
	for _, e := range r.excluded[:exclRows] {
		pathW = max(pathW, len([]rune(relTo(r.path, e.Path)))+1)
	}
	pathW = max(min(pathW, w-14-12-10-34), 24)
	lines = append(lines, "")
	if len(r.kids) == 0 && len(sub) == 0 {
		add("folders", sDim.Render("none"))
	} else {
		add("folders", fmt.Sprintf("%d", len(r.kids)))
		style := sOK // green: backed up
		if r.excl != nil {
			style = sFail // red: left out, like the excluded list
		}
		lines = append(lines, listTable(w, pathW, []string{"", "NAME", "SIZE", "FILES"}, sub, style))
	}

	lines = append(lines, "")
	if r.excl != nil {
		// everything in here is left out: no second list
	} else if len(r.excluded) == 0 {
		add("excluded", sDim.Render("nothing in here"))
	} else {
		var b int64
		partial := false
		for _, e := range r.excluded {
			b += e.bytes
			partial = partial || e.partial
		}
		at := ""
		if partial {
			at = "at least "
		}
		add("excluded", fmt.Sprintf("%s items, %s%s", humanize.Comma(r.res.ExcludedCount), at, ops.HumanBytes(b)))
		var out [][]string
		r.exclShown = exclRows
		for j, e := range r.excluded[:exclRows] {
			size, files := ops.HumanBytes(e.bytes), humanize.Comma(e.files)
			if e.partial {
				size, files = "≥"+size, "≥"+files
			}
			p := "  " + relTo(r.path, e.Path)
			if e.IsDir {
				p += "/"
			}
			if r.cursor == len(r.kids)+j {
				p = "▌ " + strings.TrimPrefix(p, "  ")
			}
			out = append(out, []string{"", p, size, files, e.Reason + sDim.Render("  ← ") + originLabel(e.Origin, r.set, set)})
		}
		if more := len(r.excluded) - exclRows; more > 0 {
			out = append(out, []string{"", fmt.Sprintf("+ %d more folders", more), "", "", ""})
		}
		lines = append(lines, listTable(w, pathW, []string{"", "PATH", "SIZE", "FILES", "EXCLUDED BY"}, out, sFail))
	}
	return sBox.Width(m.w-4).Render(strings.Join(lines, "\n")) + "\n " + v.reportHelp()
}

func (v *statusView) reportHelp() string {
	r := v.stack[len(v.stack)-1]
	if r.excl != nil || (r.cursor >= len(r.kids) && r.cursor-len(r.kids) < r.exclShown) {
		return help("↑↓", "select", "enter/→", "open it", "esc/←", "back", "p", "edit the rule", "r", "rescan")
	}
	return help("↑↓", "select", "enter/→", "open it", "esc/←", "back", "p", "edit .backup.json", "r", "rescan")
}

// ruleWhere says where an exclusion is written.
func ruleWhere(origin, setName string) string {
	switch origin {
	case "global":
		return "the global excludes in " + tilde(cfg.Path()) + sDim.Render(" (every set)")
	case "set":
		return "the excludes of set " + setName + " in " + tilde(cfg.Path())
	case "":
		return "a built-in rule"
	}
	return tilde(origin)
}

// relTo shows p relative to dir when it is inside it.
func relTo(dir, p string) string {
	if rel, err := filepath.Rel(dir, p); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return tilde(p)
}

// lastRun describes the set's last successful backup, if any.
func lastRun(m *model, setName string) string {
	var best *cfg.RunState
	for _, p := range m.cfg.Pairs() {
		if p.Set != setName {
			continue
		}
		if run := m.state.Runs[p.Key()]; run != nil && !run.LastSuccess.IsZero() && (best == nil || run.LastSuccess.After(best.LastSuccess)) {
			best = run
		}
	}
	if best == nil {
		return sWarn.Render("none yet: nothing here is backed up")
	}
	return Ago(time.Now(), best.LastSuccess)
}
