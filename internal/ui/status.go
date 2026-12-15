package ui

import (
	"fmt"
	"github.com/helloguille/bak/internal/sched"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	ltable "github.com/charmbracelet/lipgloss/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/dustin/go-humanize"
	"github.com/helloguille/bak/internal/assistant"
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ops"
	"github.com/helloguille/bak/internal/volume"
)

type statusView struct {
	cursor     int
	closed     bool          // details panel hidden (it is open by default)
	inSet      bool          // entered the selected set: arrows move over its paths
	pathCursor int           // selected row inside the set: include paths, then excluded ones
	exclShown  int           // excluded rows on screen, set by detailView
	stack      []*pathReport // open path reports, innermost last
}

func (v *statusView) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if k.String() == "v" { // the disks live in their own tab now
		return m.switchTab(tabDisks)
	}
	if m.cfg == nil {
		return nil
	}
	rows := Rows(m.cfg, m.state, time.Now())
	if len(rows) == 0 {
		return nil
	}
	if v.cursor >= len(rows) {
		v.cursor = len(rows) - 1
	}
	r := rows[v.cursor]
	if len(v.stack) > 0 {
		return v.reportKey(m, k.String())
	}
	if v.inSet {
		paths := ops.Includes(m.cfg.Sets[r.Set])
		excl := v.selectedExcl(m, r.Set, len(paths))
		switch k.String() {
		case "up", "k":
			v.pathCursor = max(v.pathCursor-1, 0)
			return nil
		case "down", "j":
			v.pathCursor = min(v.pathCursor+1, max(len(paths)+v.exclShown-1, 0))
			return nil
		case "enter", "right", "l", "e":
			if excl != nil {
				return v.openExcluded(m, *excl)
			} else if v.pathCursor < len(paths) {
				return v.openReport(m, paths[v.pathCursor])
			}
			return nil
		case "p":
			if excl != nil {
				return editRule(excl.Origin)
			}
			if v.pathCursor < len(paths) {
				return editPolicy(paths[v.pathCursor])
			}
			return nil
		case "esc", "left", "h", "backspace":
			v.inSet = false
			return nil
		}
	}
	switch k.String() {
	case "up", "k":
		v.cursor = max(v.cursor-1, 0)
	case "down", "j":
		v.cursor = min(v.cursor+1, len(rows)-1)
	case "enter", "right", "l":
		v.inSet, v.pathCursor, v.closed = true, 0, false
	case "esc":
		v.closed = !v.closed
	case "b":
		m.enqueue(assistant.Job{Kind: "backup", Set: r.Set, Storage: r.Storage})
	case "S":
		if !m.auto.Running(time.Now()) {
			return installAuto()
		}
	case "B":
		due := ops.Due(m.cfg, m.state, time.Now())
		for _, p := range due {
			m.enqueue(assistant.Job{Kind: "backup", Set: p.Set, Storage: p.Storage})
		}
		if len(due) == 0 {
			m.flash = "nothing is due"
		}
	case "c":
		m.enqueue(assistant.Job{Kind: "check", Storage: r.Storage})
	case "p":
		m.enqueue(assistant.Job{Kind: "prune", Storage: r.Storage})
	case "r":
		m.reload()
		m.scanForce = true
		m.flash = "reloaded config and state; rescanning"
	}
	return nil
}

func (v *statusView) view(m *model) string {
	if len(v.stack) > 0 && m.cfgErr == nil {
		return "\n" + v.reportView(m)
	}
	if m.cfgErr != nil {
		return "\n " + sFail.Render("Config problem") + "\n\n " + strings.ReplaceAll(m.cfgErr.Error(), "\n", "\n ") +
			"\n\n " + sDim.Render("Fix it with `bak config`, or ask the assistant (tab 4) to write one with you.")
	}
	banner := ""
	if n := newDisks(m.cfg); n != "" {
		banner = "\n " + sAccent.Render("● ") + n + sDim.Render(", press ") + sKey.Render("3") + sDim.Render(" to register") + "\n"
	}
	banner = "\n " + autoLine(m.auto, time.Now()) + "\n" + banner
	rows := Rows(m.cfg, m.state, time.Now())
	if len(rows) == 0 {
		return banner + "\n " + sDim.Render("No sets configured yet. Ask the assistant (tab 4) or run `bak config`.")
	}
	if v.cursor >= len(rows) {
		v.cursor = len(rows) - 1
	}
	w := m.w - 2
	trows := make([][]string, len(rows))
	for i, r := range rows {
		size, files := m.scanCells(r.Set)
		mark := "  " // the row the arrows move gets a bar, not only a highlight
		if i == v.cursor && !v.inSet {
			mark = "▌ "
		}
		badge, detail := m.statusBadge(r)
		r.Next = m.expectedNext(r)
		last := r.LastOK
		if r.Run != nil && !r.Run.LastSuccess.IsZero() { // what that backup added
			last += "  +" + ops.HumanBytes(r.Run.NewBytes)
		}
		status := badge
		if detail != "" {
			status += " " + detail
		}
		trows[i] = []string{mark, r.Set, r.Storage, r.Schedule, last, r.Next, size, files, status}
	}
	mk := func() *ltable.Table {
		return ltable.New().
			Border(lipgloss.NormalBorder()).
			BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
			BorderColumn(false).BorderHeader(true).BorderStyle(lipgloss.NewStyle().Foreground(cFaint)).
			Wrap(false).
			Headers("", "SET", "STORAGE", "EVERY", "LAST OK", "NEXT", "SIZE", "FILES", "STATUS").
			Rows(trows...).
			StyleFunc(func(row, col int) lipgloss.Style {
				st := lipgloss.NewStyle().PaddingRight(2)
				if col == 0 {
					st = st.PaddingRight(0)
				}
				switch {
				case row == ltable.HeaderRow:
					return st.Inherit(sHeader)
				case row == v.cursor && col == 0 && !v.inSet:
					return st.Inherit(selRow).Foreground(cAccent) // the bar
				case row == v.cursor && col < 8: // the STATUS label keeps its own colours, nothing after it
					if v.inSet { // the arrows are inside the set now: a quiet mark of where you are
						return st.Inherit(selIdle)
					}
					return st.Inherit(selRow)
				case col == 4 || col == 5:
					return st.Foreground(cDim)
				}
				return st
			})
	}
	t := mk()
	if lipgloss.Width(t.String()) > w {
		t = mk().Width(w)
	}

	var b strings.Builder
	b.WriteString(banner)
	b.WriteString("\n" + indent(t.String(), " ") + "\n")

	if !v.closed {
		b.WriteString("\n" + v.detailView(m, rows[v.cursor]))
	} else {
		b.WriteString("\n " + sHeader.Render("CHECKS") + "\n")
		nameW := 8
		for _, name := range m.cfg.StorageNames() {
			nameW = max(nameW, len(name)+2)
		}
		for _, name := range m.cfg.StorageNames() {
			vs := m.state.Verify[name]
			line := cell(name, nameW)
			switch {
			case vs == nil:
				line += sDim.Render("never checked")
			case vs.OK:
				line += sOK.Render("✓ ") + sDim.Render(vs.At.Local().Format("2006-01-02")+"  "+vs.Summary)
			default:
				line += sFail.Render("✗ "+vs.At.Local().Format("2006-01-02")+"  ") + vs.Summary
			}
			b.WriteString(" " + cell(line, w) + "\n")
		}
	}
	if n := len(m.joblog); n > 0 {
		b.WriteString("\n " + sHeader.Render("ACTIVITY") + "\n")
		for _, l := range m.joblog[max(0, n-4):] {
			b.WriteString(" " + cell(sDim.Render(l), w) + "\n")
		}
	}
	if v.inSet {
		if rows := Rows(m.cfg, m.state, time.Now()); v.cursor < len(rows) && v.selectedExcl(m, rows[v.cursor].Set, len(ops.Includes(m.cfg.Sets[rows[v.cursor].Set]))) != nil {
			b.WriteString("\n " + help("↑↓", "select path", "enter/→", "path report", "p", "edit the rule", "esc/←", "back to sets", "r", "rescan"))
		} else {
			b.WriteString("\n " + help("↑↓", "select path", "enter/→", "path report", "p", "edit .backup.json", "esc/←", "back to sets", "b", "back up", "r", "rescan"))
		}
	} else {
		b.WriteString("\n " + help("↑↓", "select", "enter/→", "open set", "b", "back up", "B", "all due", "S", "automatic", "c", "check", "p", "prune", "r", "rescan"))
	}
	return b.String()
}

// scanCells gives the SIZE and FILES cells of a set from its latest scan.
func (m *model) scanCells(set string) (string, string) {
	s := m.scans[set]
	switch {
	case s == nil || (s.running && s.at.IsZero()):
		return "scanning…", ""
	case s.at.IsZero():
		return "?", ""
	}
	size, files := ops.HumanBytes(s.bytes), humanize.Comma(s.files)
	if s.truncated {
		size = "≥" + size
	}
	return size, files
}

func (v *statusView) detailView(m *model, r Row) string {
	var lines []string
	width := m.w - 8
	add := func(k, val string) { lines = append(lines, sDim.Render(cell(k, 14))+val) }
	set := m.cfg.Sets[r.Set]
	sc := m.scans[r.Set]
	// Fit the two lists into the screen: what is left after the table,
	// the fixed lines of this panel and the help line.
	used := len(m.cfg.Pairs()) + 4 + 2 + 2 + 19
	if newDisks(m.cfg) != "" {
		used += 2
	}
	listN := max(2, (m.bodyHeight()-used)/2)
	label, _ := m.statusBadge(r)
	head := label + "  " + sDim.Render("set ") + sKey.Render(r.Set) + sDim.Render("  →  storage ") + sBold.Render(r.Storage)
	if sc != nil && !sc.at.IsZero() {
		head += sDim.Render(fmt.Sprintf("   scanned %s in %s", sc.at.Local().Format("15:04"), sc.took.Round(time.Second)))
	}
	if sc != nil && sc.running && !sc.at.IsZero() { // a rescan: the old numbers stay meanwhile
		head += "   " + m.spin.View() + sDim.Render(" scanning again…")
	}
	lines = append(lines, head, "")

	if sc == nil || sc.at.IsZero() {
		add("includes", strings.Join(set.Include, ", "))
		lines = append(lines, "", m.spin.View()+" scanning"+sDim.Render(": what this set would back up, with your excludes and .backup.json policies…"))
	} else {
		total := fmt.Sprintf("%s in %s files", sBold.Render(ops.HumanBytes(sc.bytes)), humanize.Comma(sc.files))
		if sc.truncated {
			total += sWarn.Render("  (scan stopped early: at least this much)")
		}
		add("includes", total)
		// One path width for both lists, so SIZE and FILES line up across
		// them; long paths are shortened in the middle to keep room for
		// EXCLUDED BY.
		pathW := 20
		for _, d := range sc.roots {
			pathW = max(pathW, len([]rune(tilde(d.Path)))+2)
		}
		for _, e := range sc.excluded[:min(len(sc.excluded), listN)] {
			pathW = max(pathW, len([]rune(tilde(e.Path)))+3)
		}
		pathW = max(min(pathW, width-14-12-10-34), 24)
		// Included: the include list exactly as configured. Inside the set
		// (enter), the arrows pick one and enter opens its full report.
		var in [][]string
		for i, d := range sc.roots {
			label := tilde(d.Path)
			if i < len(set.Include) {
				label = set.Include[i] // as written in the config
			}
			if v.inSet && i == v.pathCursor {
				label = "▌ " + label
			} else if v.inSet {
				label = "  " + label // line up with the selected row
			}
			in = append(in, []string{"", label, ops.HumanBytes(d.Bytes), humanize.Comma(d.Files)})
		}
		lines = append(lines, listTable(width, pathW, []string{"", "PATH", "SIZE", "FILES"}, in, sOK))

		if len(sc.excluded) > 0 {
			lines = append(lines, "")
			var skipped int64
			for _, e := range sc.excluded {
				skipped += e.bytes
			}
			add("excluded", fmt.Sprintf("%s items, at least %s", humanize.Comma(sc.exclCount), ops.HumanBytes(skipped))+policiesNote(m.cfg, set))
			var out [][]string
			v.exclShown = min(len(sc.excluded), listN)
			for j, e := range sc.excluded[:v.exclShown] {
				size, files := ops.HumanBytes(e.bytes), humanize.Comma(e.files)
				if e.partial {
					size, files = "≥"+size, "≥"+files
				}
				p := tilde(e.Path)
				if e.IsDir {
					p += "/"
				}
				if v.inSet && v.pathCursor == len(sc.roots)+j {
					p = "▌ " + p
				} else if v.inSet {
					p = "  " + p // line up with the selected row
				}
				out = append(out, []string{"", p, size, files, e.Reason + sDim.Render("  ← ") + originLabel(e.Origin, r.Set, set)})
			}
			lines = append(lines, listTable(width, pathW, []string{"", "PATH", "SIZE", "FILES", "EXCLUDED BY"}, out, sFail))
		}
	}

	now := time.Now()
	var cards []string
	var keys, vals []string
	kv := func(k, val string) { keys, vals = append(keys, k), append(vals, val) }
	card := func(title string) { // a section: title, then label / value lines
		t := strings.ToLower(title) + " "
		out := []string{sDim.Render(t) + sFaint.Render(strings.Repeat("─", max(width-len(t), 0)))}
		for i := range keys {
			out = append(out, sDim.Render(cell(keys[i], 14))+vals[i])
		}
		cards = append(cards, strings.Join(out, "\n"))
		keys, vals = nil, nil
	}

	// NEXT BACKUP: when the hourly job will start it, not only when it is due.
	sch, _ := cfg.ParseSchedule(r.Pair.Target.Schedule)
	run := r.Run
	switch {
	case sch.Manual():
		kv("when", sDim.Render("only when you start it (b)"))
	default:
		var last time.Time
		if run != nil {
			last = run.LastSuccess
		}
		due := sch.Next(last)
		if at, ok := m.auto.Expected(due, now); ok {
			kv("when", sDim.Render("in "+Until(now, at)))        // grey: the future matters less than what happened
			if ok, why := ops.Available(m.cfg, r.Storage); !ok { // only worth saying when it is not
				kv("needs", sWarn.Render(why))
			}
		} else {
			kv("when", sWarn.Render("not on its own"))
			kv("due", dueText(now, due)+sDim.Render("  (automatic backups off: S)"))
		}
	}
	kv("every", sDim.Render(r.Pair.Target.Schedule))
	card("NEXT BACKUP")

	switch {
	case run == nil || run.LastSuccess.IsZero():
		kv("when", sDim.Render("never"))
	default:
		kv("when", Ago(now, run.LastSuccess))
		kv("files", humanize.Comma(run.Files))
		kv("size", ops.HumanBytes(run.Bytes))
		kv("stored", ops.HumanBytes(run.NewBytes)+" new")
	}
	if run != nil && run.LastError != "" {
		kv("error", sFail.Render(run.LastErrorAt.Local().Format("2006-01-02 15:04")+" "+run.LastError))
	}
	if run != nil && run.Warnings > 0 {
		kv("warnings", sWarn.Render(fmt.Sprintf("%d files could not be read", run.Warnings)))
	}
	card("LAST BACKUP")

	kv("name", r.Storage)
	kv("keeps", r.Pair.Target.Keep.String()) // retention is per storage
	if st := m.cfg.Storages[r.Storage]; st != nil {
		if st.Type == "local" && st.Volume != "" {
			where := sWarn.Render("not connected")
			if p, err := ops.LocalPath(m.cfg, st); err == nil {
				where = p
			}
			label := st.Volume
			if v := m.cfg.Volumes[st.Volume]; v != nil {
				label = v.Label
			}
			kv("disk", label)
			kv("path", where)
		} else {
			kv("where", describeStorage(m.cfg, st))
		}
	}
	card("STORAGE")

	if vs := m.state.Verify[r.Storage]; vs == nil {
		kv("when", sDim.Render("never"))
	} else {
		result := sOK.Render("✓ ok")
		if !vs.OK {
			result = sFail.Render("✗ failed")
		}
		kv("when", Ago(now, vs.At))
		kv("result", result)
	}
	card("LAST CHECK")

	for _, c := range cards {
		lines = append(lines, "", c)
	}
	return sBox.Width(m.w - 4).Render(strings.Join(lines, "\n"))
}

func describeStorage(c *cfg.Config, s *cfg.Storage) string {
	switch s.Type {
	case "local":
		if s.Volume != "" {
			where := "not connected"
			if p, err := ops.LocalPath(c, s); err == nil {
				where = p
			}
			return fmt.Sprintf("disk %s (%s), %s", s.Volume, c.Volumes[s.Volume].Label, where)
		}
		return "local " + s.Path
	case "sftp":
		return "sftp " + s.Host + ":" + s.Path
	case "gcs":
		return "gs://" + s.Bucket + "/" + s.Prefix
	case "s3":
		return "s3 " + s.Endpoint + "/" + s.Bucket + "/" + s.Prefix
	}
	return s.Type
}

// newDisks names external, writable, unregistered disks that are mounted now.
func newDisks(c *cfg.Config) string {
	var names []string
	for _, in := range volume.Mounted() {
		if !in.External || !in.Writable || in.TimeMachine {
			continue
		}
		known := false
		for _, v := range c.Volumes {
			known = known || strings.EqualFold(v.UUID, in.UUID)
		}
		if !known {
			names = append(names, in.Name)
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return "New disk detected: " + sBold.Render(names[0])
	}
	return fmt.Sprintf("%d new disks detected: %s", len(names), sBold.Render(strings.Join(names, ", ")))
}

// originLabel says where an exclude rule was written, in words:
// the global config, the set's config, or a folder's .backup.json.
func originLabel(origin, setName string, set *cfg.Set) string {
	switch origin {
	case "global":
		return sDim.Render("global")
	case "set":
		return sDim.Render(setName + " set")
	case "":
		return sDim.Render("-")
	}
	short := tilde(origin)
	for _, root := range ops.Includes(set) { // "airlineceo/.backup.json" under ~/webapps
		if rel, ok := strings.CutPrefix(origin, root+string(filepath.Separator)); ok {
			short = rel
		}
	}
	return sDim.Render(short)
}

// listTable renders a borderless Lip Gloss table whose first column holds
// labels (dim), second column paths (pathStyle) and third onwards values.
// Columns have fixed widths (labels 14, paths pathW, SIZE 12, FILES 10), so
// tables drawn with the same pathW line up under each other.
func listTable(width, pathW int, headers []string, rows [][]string, pathStyle lipgloss.Style) string {
	for _, r := range rows {
		if strings.HasPrefix(r[1], "▌ ") || strings.HasPrefix(r[1], "  ") {
			headers = append([]string{}, headers...)
			headers[1] = "  " + strings.TrimLeft(headers[1], " ") // over the names, not the cursor
		}
	}
	for _, r := range rows {
		r[1] = shortenMiddle(r[1], pathW)
		if strings.HasPrefix(r[1], "▌ ") { // the highlight must run through coloured parts too
			for i := range r {
				r[i] = ansi.Strip(r[i])
			}
		}
	}
	return ltable.New().
		Border(lipgloss.HiddenBorder()).
		BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
		BorderColumn(false).BorderHeader(false).
		Wrap(false).
		Headers(headers...).Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			st := lipgloss.NewStyle()
			selected := row >= 0 && row < len(rows) && strings.HasPrefix(rows[row][1], "▌ ")
			if selected && col > 0 { // the whole row, like the selected set
				st = st.Inherit(selRow)
			}
			switch col {
			case 0:
				st = st.Width(14).Foreground(cDim) // labels, lined up with the panel's labels
			case 1:
				st = st.Width(pathW + 2)
			case 2:
				st = st.Width(12)
			case 3:
				st = st.Width(10)
			}
			switch {
			case col == 0:
			case row == ltable.HeaderRow:
				st = st.Inherit(sHeader)
			case col == 1 && (strings.HasSuffix(rows[row][1], "more folders") || strings.HasSuffix(rows[row][1], "(files directly in it)")):
				st = st.Foreground(cDim)
			case selected:
			case col == 1:
				st = st.Inherit(pathStyle)
			case col == 3:
				st = st.Foreground(cDim)
			}
			return st
		}).String()
}

// shortenMiddle cuts a long path to n runes, keeping both ends:
// ~/Pictures/Photos Library…/storage/tmp/
func shortenMiddle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n || n < 8 {
		return s
	}
	head := (n - 1) / 2
	return string(r[:head]) + "…" + string(r[len(r)-(n-1-head):])
}

// sFaint draws quiet separator lines.
var sFaint = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#E2E2EA", Dark: "#34343F"})

// selRow is the row the arrows move; selIdle a selection you came from.
var (
	selRow  = lipgloss.NewStyle().Bold(true).Foreground(cText).Background(cAccentBg)
	selIdle = lipgloss.NewStyle().Foreground(cText).Background(lipgloss.AdaptiveColor{Light: "#ECECF2", Dark: "#2A2A36"})
)

// badge draws a short status word on a coloured background.
func badge(word string, bg lipgloss.TerminalColor) string {
	return lipgloss.NewStyle().Bold(true).Padding(0, 1).
		Foreground(lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#16161E"}).Background(bg).Render(word)
}

var cGrey = lipgloss.AdaptiveColor{Light: "#9A9AB0", Dark: "#6E6E86"}

// statusBadge gives the STATUS cell of a row: a coloured word (OK, DUE,
// WARN, FAILED, RUNNING, QUEUED, NEVER RUN, OFFLINE) and the detail after it.
func (m *model) statusBadge(r Row) (string, string) {
	j := assistant.Job{Kind: "backup", Set: r.Set, Storage: r.Storage}
	if m.job != nil && m.job.job == j {
		return badge("RUNNING", cAccent), "since " + Ago(time.Now(), m.job.start)
	}
	for _, q := range m.queue {
		if q == j {
			return badge("QUEUED", cAccent), "waits for the current job"
		}
	}
	detail := r.Status
	if r.Run != nil && !r.Run.LastSuccess.IsZero() {
		detail = "" // sizes and times have their own columns
		if r.Run.Warnings > 0 {
			detail = fmt.Sprintf("%d files could not be read", r.Run.Warnings)
		}
	}
	switch {
	case strings.HasPrefix(r.Status, "FAILED "):
		return badge("FAILED", cFail), strings.TrimPrefix(r.Status, "FAILED ")
	case r.Health == healthFail:
		return badge("SETUP", cFail), r.Status
	case !strings.HasPrefix(r.Status, "ok") && r.Status != "not run yet" && r.Health == healthNever:
		return badge("OFFLINE", cGrey), r.Status // waiting for a disk, folder not found
	case r.Health == healthNever:
		return badge("NEVER RUN", cGrey), sDim.Render("press b to back up now")
	case r.Health == healthWarn:
		return badge("WARN", cWarn), detail
	case r.Health == healthDue:
		return badge("DUE", cWarn), detail
	}
	return badge("OK", cOK), detail
}

// indent prefixes every line of s.
func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

// selectedExcl is the excluded row under the cursor, or nil when the cursor
// is on an include path.
func (v *statusView) selectedExcl(m *model, set string, nPaths int) *leftOut {
	sc := m.scans[set]
	j := v.pathCursor - nPaths
	if !v.inSet || sc == nil || j < 0 || j >= min(v.exclShown, len(sc.excluded)) {
		return nil
	}
	return &sc.excluded[j]
}

// autoLine says whether backups run on their own: the hourly job.
func autoLine(s sched.Status, now time.Time) string {
	label := sDim.Render("automatic backups  ")
	switch {
	case !s.Installed:
		return label + badge("OFF", cWarn) + sDim.Render("  nothing runs on its own; NEXT is only when a backup is due. Press ") + sKey.Render("S") + sDim.Render(" to turn on")
	case !s.Loaded:
		return label + badge("STOPPED", cFail) + sDim.Render("  installed but not active. Press ") + sKey.Render("S") + sDim.Render(" to start it again")
	case s.LastCheck.IsZero():
		return label + badge("ON", cOK) + sDim.Render("  checks every hour, first check soon")
	case !s.Running(now):
		return label + badge("LATE", cWarn) + sDim.Render("  last hourly check "+Ago(now, s.LastCheck)+"; the computer may have slept. Press ") + sKey.Render("S") + sDim.Render(" to restart it")
	}
	return label + badge("ON", cOK) + sDim.Render("  checks every hour, last check "+Ago(now, s.LastCheck))
}

type autoMsg struct {
	text string
	err  error
}

// installAuto installs (or reinstalls) the hourly job.
func installAuto() tea.Cmd {
	return func() tea.Msg {
		bin, err := os.Executable()
		if err != nil {
			return autoMsg{err: err}
		}
		if b, err := filepath.EvalSymlinks(bin); err == nil {
			bin = b
		}
		if _, err := sched.Install(bin); err != nil {
			return autoMsg{err: err}
		}
		return autoMsg{text: "automatic backups are on: bak checks every hour what is due"}
	}
}

// expectedNext is when the hourly job will actually start the pair's next
// backup: the first check after it is due. Without the job, the due time.
func (m *model) expectedNext(r Row) string {
	sch, err := cfg.ParseSchedule(r.Pair.Target.Schedule)
	if err != nil || sch.Manual() {
		return r.Next
	}
	var last time.Time
	if r.Run != nil {
		last = r.Run.LastSuccess
	}
	now := time.Now()
	at, ok := m.auto.Expected(sch.Next(last), now)
	if !ok {
		return r.Next
	}
	return "in " + Until(now, at)
}

// dueText: "now" when overdue, else "in 3h".
func dueText(now, due time.Time) string {
	if !now.Before(due) {
		return "now"
	}
	return "in " + Until(now, due)
}

// policiesNote says, next to what is excluded, whether .backup.json files
// take part; they are one source of the exclusions.
func policiesNote(c *cfg.Config, set *cfg.Set) string {
	if c.ReadPolicies(set) {
		return sDim.Render("   using .backup.json files")
	}
	return sDim.Render("   ") + sWarn.Render(".backup.json files ignored")
}
