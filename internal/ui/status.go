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
	case "B": // every set to every storage it can reach now
		var skipped []string
		for _, r := range rows {
			ok, _ := ops.Available(m.cfg, r.Storage)
			if !ok || !ops.Initialised(m.cfg, r.Set, r.Storage) || ops.NeedsMigration(m.cfg, r.Set, r.Run) {
				skipped = append(skipped, r.Set+" → "+r.Storage)
				continue
			}
			m.enqueue(assistant.Job{Kind: "backup", Set: r.Set, Storage: r.Storage})
		}
		if len(skipped) > 0 {
			m.flash = "not now (storage not reachable or not set up): " + strings.Join(skipped, ", ")
		}
	case "M":
		if ops.NeedsMigration(m.cfg, r.Set, r.Run) {
			m.enqueue(assistant.Job{Kind: "migrate", Set: r.Set, Storage: r.Storage})
		} else {
			m.flash = r.Set + " → " + r.Storage + ": nothing to migrate"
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
			"\n\n " + sDim.Render("Fix it in Plan (tab "+tabKey(tabPlan)+"), or ask the assistant (tab "+tabKey(tabAssistant)+") to write one with you.")
	}
	banner := "\n " + autoLine(m.auto, time.Now(), m.reach()) + "\n"
	rows := Rows(m.cfg, m.state, time.Now())
	if len(rows) == 0 {
		return banner + "\n " + sDim.Render("No sets configured yet. Ask the assistant (tab "+tabKey(tabAssistant)+") or write it in Plan (tab "+tabKey(tabPlan)+").")
	}
	if v.cursor >= len(rows) {
		v.cursor = len(rows) - 1
	}
	w := m.w - 2
	// Left: the sets, each with its status label. Right: everything about
	// the selected one.
	multi := map[string]int{}
	for _, r := range rows {
		multi[r.Set]++
	}
	inner := listInner(m.cfg) // the same width as the Snapshots column
	leftW := inner + 4        // plus border and padding
	var left []string
	for i, r := range rows {
		name := r.Set
		if multi[r.Set] > 1 { // a set with several storages: one row each
			name += " → " + r.Storage
		}
		text := " " + name + strings.Repeat(" ", max(inner-2-len([]rune(name)), 1))
		bad := r.Health == healthFail || r.Health == healthWarn // red: something needs a look
		var line string
		switch {
		case i == v.cursor && !v.inSet:
			st := selRow
			if bad {
				st = st.Foreground(cFail)
			}
			line = sAccent.Render("▌") + st.Render(text)
		case i == v.cursor: // the arrows are inside the set now: a quiet mark
			st := selIdle
			if bad {
				st = st.Foreground(cFail)
			}
			line = " " + st.Render(text)
		case bad:
			line = " " + sFail.Render(text)
		default:
			line = " " + text
		}
		left = append(left, line)
	}
	right := v.detailView(m, rows[v.cursor], w-leftW-1-6) // the panel adds border and padding
	frame := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFaint).Padding(0, 1)
	leftCol := frame.Width(leftW - 2).Height(lipgloss.Height(right) - 2).Render(strings.Join(left, "\n"))
	leftCol = titledTop(leftCol, "sets")

	var b strings.Builder
	b.WriteString(banner + "\n")
	b.WriteString(indent(lipgloss.JoinHorizontal(lipgloss.Top, leftCol, " ", right), " ") + "\n")

	if n := len(m.joblog); n > 0 {
		b.WriteString("\n " + sHeader.Render("ACTIVITY") + "\n")
		for _, l := range m.joblog[max(0, n-4):] {
			b.WriteString(" " + cell(sDim.Render(l), w) + "\n")
		}
	}
	rows = Rows(m.cfg, m.state, time.Now())
	if v.inSet {
		if v.cursor < len(rows) && v.selectedExcl(m, rows[v.cursor].Set, len(ops.Includes(m.cfg.Sets[rows[v.cursor].Set]))) != nil {
			b.WriteString("\n " + help("p", "edit the rule", "esc", "back to sets", "r", "rescan"))
		} else {
			b.WriteString("\n " + help("p", "edit .backup.json", "esc", "back to sets", "b", "back up this set now", "r", "rescan"))
		}
	} else if v.cursor < len(rows) && ops.NeedsMigration(m.cfg, rows[v.cursor].Set, rows[v.cursor].Run) {
		b.WriteString("\n " + help("M", "migrate its snapshots", "c", "check", "r", "rescan"))
	} else {
		b.WriteString("\n " + help("b", "back up this set now", "B", "back up everything now", "c", "check", "p", "prune", "r", "rescan"))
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

func (v *statusView) detailView(m *model, r Row, width int) string {
	var lines []string
	add := func(k, val string) { lines = append(lines, sDim.Render(cell(k, 14))+val) }
	set := m.cfg.Sets[r.Set]
	sc := m.scans[r.Set]
	// Fit the two lists into the screen: what is left after the table,
	// the fixed lines of this panel and the help line.
	used := 4 + 2 + 2 + 19
	listN := max(2, (m.bodyHeight()-used)/2)
	label, why := m.statusBadge(r)
	head := label + "  " + sDim.Render("storage ") + sBold.Render(r.Storage) + sDim.Render("  →  set ") + sKey.Render(r.Set)
	if sc != nil && sc.running && !sc.at.IsZero() { // a rescan: the old numbers stay meanwhile
		head += "   " + m.spin.View() + sDim.Render(" scanning again…")
	}
	lines = append(lines, head)
	if why != "" && !strings.Contains(label, "OFFLINE") { // what the label means; OFFLINE says it already
		lines = append(lines, why)
	}
	lines = append(lines, "")

	if sc == nil || sc.at.IsZero() {
		add("includes", strings.Join(set.Include, ", "))
		lines = append(lines, "", m.spin.View()+sDim.Render(" scanning"))
	} else {
		if sc.truncated {
			lines = append(lines, sWarn.Render("scan stopped early: the totals are at least this much"))
		}
		var skipped int64
		for _, e := range sc.excluded {
			skipped += e.bytes
		}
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
		pathW = max(min(pathW, width-26, 60), 24)
		// Included: the include list exactly as configured. Inside the set
		// (enter), the arrows pick one and enter opens its full report.
		var in [][]string
		for i, d := range sc.roots {
			label := tilde(d.Path)
			if i < len(set.Include) {
				label = set.Include[i] // as written in the config
			}
			size, files := ops.HumanBytes(d.Bytes), humanize.Comma(d.Files)
			if v.inSet && i == v.pathCursor {
				label = "▌ " + label
			} else if v.inSet {
				label = "  " + label // line up with the selected row
			}
			in = append(in, []string{"", label, size, files})
		}
		// One table: the includes, then what is left out of them, each
		// group opened by a line with its totals.
		kinds := []byte{'h'}
		for range in {
			kinds = append(kinds, 'i')
		}
		in = append([][]string{{"", "included", ops.HumanBytes(sc.bytes), humanize.Comma(sc.files)}}, in...)
		if len(sc.excluded) > 0 {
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
				out = append(out, []string{"", p, size, files}) // why: in the path's own report
			}
			var exclFiles int64
			for _, e := range sc.excluded {
				exclFiles += e.files
			}
			at := "" // "≥": some of it was not measured to the end
			for _, e := range sc.excluded {
				if e.partial {
					at = "≥"
				}
			}
			if sc.exclCount > int64(len(sc.excluded)) {
				at = "≥"
			}
			in = append(in, []string{"", "excluded", at + ops.HumanBytes(skipped), at + humanize.Comma(exclFiles)})
			kinds = append(kinds, 'h')
			for range out {
				kinds = append(kinds, 'x')
			}
			in = append(in, out...)
		}
		lines = append(lines, sectionHead("paths", "", width), groupList(pathW, dropFirst(in), kinds))
		if len(sc.excluded) > 0 {
			if !m.cfg.ReadPolicies(set) { // the usual case goes unsaid
				add(".backup.json", policiesNote(m.cfg, set))
			}
		}
	}

	now := time.Now()
	var cards []string
	var keys, vals []string
	kv := func(k, val string) { keys, vals = append(keys, k), append(vals, val) }
	card := func(title string) { // a section: title, then label / value lines
		out := []string{sectionHead(strings.ToLower(title), "", width)}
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
			kv("when", sDim.Render("in "+Until(now, at))) // grey: the future matters less than what happened
		} else {
			kv("due", dueText(now, due)) // whether it starts on its own: the footer says
		}
	}
	kv("every", sDim.Render(r.Pair.Target.Schedule))
	kv("keeps", sDim.Render(r.Pair.Target.Keep.String())) // the storage is in the panel's title
	if set.Open() {                                       // encrypted is the default: only the exception is said
		val := sWarn.Render("no")
		if dir, err := ops.LatestDir(m.cfg, r.Storage, r.Set); err == nil && dir != "" {
			val += sDim.Render(" | readable copy " + tilde(dir))
		}
		kv("encrypted", val)
	}
	card("NEXT BACKUP")

	switch {
	case run == nil || run.LastSuccess.IsZero():
		kv("when", sDim.Render("never"))
	default:
		kv("when", Ago(now, run.LastSuccess))
		// The table shows what is on disk now; say only how that differs.
		if sc != nil && !sc.at.IsZero() && sc.at.After(run.LastSuccess) && (sc.files != run.Files || sc.bytes != run.Bytes) {
			df, db := sc.files-run.Files, sc.bytes-run.Bytes
			sign := "+"
			if db < 0 {
				sign, db = "−", -db
			}
			kv("since then", fmt.Sprintf("%+d files | %s%s", df, sign, ops.HumanBytes(db)))
		}
	}
	if run != nil && run.LastError != "" {
		kv("error", sFail.Render(run.LastErrorAt.Local().Format("2006-01-02 15:04")+" "+run.LastError))
	}
	if run != nil && run.Warnings > 0 {
		kv("warnings", sWarn.Render(fmt.Sprintf("%d files could not be read", run.Warnings)))
	}
	card("LAST BACKUP")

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
	return sBox.Width(width + 4).Render(strings.Join(lines, "\n"))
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
	return listTableL(width, pathW, 14, headers, rows, pathStyle)
}

// listTableL is listTable with a label column labelW wide (0: none).
func listTableL(width, pathW, labelW int, headers []string, rows [][]string, pathStyle lipgloss.Style) string {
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
				st = st.Width(labelW).Foreground(cDim) // labels, lined up with the panel's labels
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
	// sYou is the band behind your own messages in the assistant.
	sYou = lipgloss.NewStyle().Foreground(cText).Background(lipgloss.AdaptiveColor{Light: "#F0F0F0", Dark: "#2E2E2E"})
)

// badge draws a short status word on a coloured background.
// offlineLabel is how a storage that cannot be reached is named everywhere.
func offlineLabel(storage string) string {
	return badge("OFFLINE", cGrey) + " " + sDim.Render("storage ") + sBold.Render(storage)
}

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
	case strings.HasPrefix(r.Status, "MIGRATE "):
		return badge("MIGRATE", cFail), strings.TrimPrefix(r.Status, "MIGRATE ")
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

// autoBadgeOf is the one way automatic backups are shown, in Overview and
// in the footer: "automatic backups" and a coloured label.
func autoBadgeOf(s sched.Status, now time.Time, r reach) string {
	label := sDim.Render("automatic backups ")
	switch {
	case !s.Installed:
		return label + badge("OFF", cWarn)
	case !s.Loaded:
		return label + badge("STOPPED", cFail)
	case !s.LastCheck.IsZero() && !s.Running(now):
		return label + badge("LATE", cWarn)
	case r.total > 0 && len(r.off) == r.total:
		return label + badge("WAITING", cWarn)
	case len(r.off) > 0:
		return label + badge("PARTIAL", cWarn)
	}
	return label + badge("ON", cOK)
}

// reach says which storages the sets back up to cannot be reached now
// (a disk that is unplugged): the hourly job runs, but cannot back up there.
type reach struct {
	off   []string // the storages that cannot be reached
	total int      // storages in use
}

func (m *model) reach() reach {
	var r reach
	if m.cfg == nil { // the config does not load: nothing to reach yet
		return r
	}
	seen := map[string]bool{}
	for _, p := range m.cfg.Pairs() {
		if seen[p.Storage] {
			continue
		}
		seen[p.Storage] = true
		r.total++
		if ok, _ := ops.Available(m.cfg, p.Storage); !ok {
			r.off = append(r.off, p.Storage)
		}
	}
	return r
}

// autoLine is the badge with what it means, for the top of Overview.
func autoLine(s sched.Status, now time.Time, r reach) string {
	out := autoBadgeOf(s, now, r) + "  "
	switch {
	case !s.Installed:
		return out + sDim.Render("nothing runs on its own; NEXT is only when a backup is due. Press ") + sKey.Render("S") + sDim.Render(" to turn on")
	case !s.Loaded:
		return out + sDim.Render("installed but not active. Press ") + sKey.Render("S") + sDim.Render(" to start it again")
	case !s.LastCheck.IsZero() && !s.Running(now):
		return out + sDim.Render("last hourly check "+Ago(now, s.LastCheck)+"; the computer may have slept. Press ") + sKey.Render("S") + sDim.Render(" to restart it")
	case len(r.off) > 0:
		var names []string
		for _, n := range r.off {
			names = append(names, offlineLabel(n))
		}
		return out + strings.Join(names, "  ")
	case s.LastCheck.IsZero():
		return out + sDim.Render("checks every hour, first check soon")
	}
	return out + sDim.Render("checks every hour, last check "+Ago(now, s.LastCheck))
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

// policiesNote says whether .backup.json files take part in what is
// excluded; they are one source of the exclusions.
func policiesNote(c *cfg.Config, set *cfg.Set) string {
	if c.ReadPolicies(set) {
		return sOK.Render("used")
	}
	return sWarn.Render("ignored")
}

// sectionHead starts a section of the set panel: its name, an optional
// summary, and a faint line to the edge.
func sectionHead(title, summary string, width int) string {
	h := sDim.Render(title + " ")
	if summary != "" {
		h += summary + " "
	}
	return h + sFaint.Render(strings.Repeat("─", max(width+2-lipgloss.Width(h), 0))) // to the panel's edge
}

func dropFirst(rows [][]string) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r[1:]
	}
	return out
}

// titledTop writes a title into a framed box's top border: ╭─ title ───╮.
func titledTop(box, title string) string {
	lines := strings.Split(box, "\n")
	w := lipgloss.Width(lines[0])
	t := " " + title + " "
	if w < len(t)+4 {
		return box
	}
	lines[0] = sFaint.Render("╭─") + sDim.Render(t) + sFaint.Render(strings.Repeat("─", w-3-len(t))+"╮")
	return strings.Join(lines, "\n")
}

// groupList draws grouped rows without a frame: each group ('h' row) is a
// section line with the group's totals in the size and files columns, then
// its rows.
func groupList(pathW int, rows [][]string, kinds []byte) string {
	sizeW, filesW := 9, 9 // as wide as the widest value, so none wraps
	for _, r := range rows {
		if len(r) > 2 {
			sizeW = max(sizeW, lipgloss.Width(r[1])+1)
			filesW = max(filesW, lipgloss.Width(r[2])+1)
		}
	}
	right := func(w int) lipgloss.Style { return lipgloss.NewStyle().Width(w).Align(lipgloss.Right) }
	out := []string{sHeader.Render(cell("PATH", pathW+2) + " " + right(sizeW).Render("SIZE") + " " + right(filesW).Render("FILES"))}
	for i, r := range rows {
		cells := append(append([]string{}, r...), "", "", "")
		size, files := right(sizeW), right(filesW)
		switch kinds[i] {
		case 'h': // the group's name and totals
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, sDim.Render(cell(strings.TrimSpace(cells[0]), pathW+2))+" "+
				size.Bold(true).Render(cells[1])+" "+files.Bold(true).Render(cells[2]))
		default:
			name := shortenMiddle(cells[0], pathW+2)
			sel := strings.HasPrefix(name, "▌ ")
			line := cell(name, pathW+2) + " " + size.Render(cells[1]) + " " + files.Render(cells[2])
			switch {
			case sel:
				line = sAccent.Render("▌") + selRow.Render(strings.TrimPrefix(ansi.Strip(line), "▌"))
			case kinds[i] == 'd':
				line = sDim.Render(ansi.Strip(line))
			case kinds[i] == 'x':
				line = sFail.Render(cell(name, pathW+2)) + " " + size.Render(cells[1]) + " " + files.Foreground(cDim).Render(cells[2])
			default:
				line = sOK.Render(cell(name, pathW+2)) + " " + size.Render(cells[1]) + " " + files.Foreground(cDim).Render(cells[2])
			}
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// listInner is the inner width of the framed list on the left of Overview
// and Snapshots, one width for both: the longest row either shows (a set,
// with its storage when it has several, or a set and a time ago), plus 30%.
func listInner(c *cfg.Config) int {
	natural := 0
	if c == nil {
		return 16
	}
	for name, set := range c.Sets {
		n := len([]rune(name))
		if len(set.Targets) > 1 {
			for st := range set.Targets {
				n = max(n, len([]rune(name+" → "+st)))
			}
		}
		natural = max(natural, 1+n+2+len("59m ago")+1)
	}
	return max(natural*13/10, 16)
}
