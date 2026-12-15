package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	ltable "github.com/charmbracelet/lipgloss/table"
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
	pathCursor int           // selected include path inside the set
	stack      []*pathReport // open path reports, innermost last
}

func (v *statusView) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if k.String() == "v" {
		m.wiz = newVolWizard()
		return m.wiz.init()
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
		switch k.String() {
		case "up", "k":
			v.pathCursor = max(v.pathCursor-1, 0)
			return nil
		case "down", "j":
			v.pathCursor = min(v.pathCursor+1, max(len(paths)-1, 0))
			return nil
		case "enter", "right", "l", "e":
			if v.pathCursor < len(paths) {
				return v.openReport(m, paths[v.pathCursor])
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
			"\n\n " + sDim.Render("Fix it with `bak config`, or ask the assistant (tab 3) to write one with you.")
	}
	banner := ""
	if n := newDisks(m.cfg); n != "" {
		banner = "\n " + sAccent.Render("● ") + n + sDim.Render(", press ") + sKey.Render("v") + sDim.Render(" to register") + "\n"
	}
	rows := Rows(m.cfg, m.state, time.Now())
	if len(rows) == 0 {
		return banner + "\n " + sDim.Render("No sets configured yet. Ask the assistant (tab 3) or run `bak config`.")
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
		b.WriteString("\n " + help("↑↓", "select path", "enter/→", "path report", "esc/←", "back to sets", "b", "back up", "r", "rescan"))
	} else {
		b.WriteString("\n " + help("↑↓", "select", "enter/→", "open set", "b", "back up", "B", "all due", "c", "check", "p", "prune", "r", "rescan", "v", "disks"))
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
	used := len(m.cfg.Pairs()) + 4 + 2 + 2 + 16
	if newDisks(m.cfg) != "" {
		used += 2
	}
	listN := max(2, (m.bodyHeight()-used)/2)
	head := sDim.Render("set ") + sKey.Render(r.Set) + sDim.Render("  →  storage ") + sBold.Render(r.Storage)
	if sc != nil && !sc.at.IsZero() {
		head += sDim.Render(fmt.Sprintf("   scanned %s in %s", sc.at.Local().Format("15:04"), sc.took.Round(time.Second)))
	}
	if sc != nil && sc.running {
		head += sDim.Render("   " + m.spin.View() + " scanning…")
	}
	lines = append(lines, head, "")

	if sc == nil || sc.at.IsZero() {
		add("includes", strings.Join(set.Include, ", "))
		lines = append(lines, "", sDim.Render("Measuring what this set would back up, with your excludes and .backup.json policies…"))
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
			pathW = max(pathW, len([]rune(tilde(d.Path))))
		}
		for _, e := range sc.excluded[:min(len(sc.excluded), listN)] {
			pathW = max(pathW, len([]rune(tilde(e.Path)))+1)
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
			add("excluded", fmt.Sprintf("%s items, at least %s", humanize.Comma(sc.exclCount), ops.HumanBytes(skipped)))
			var out [][]string
			for _, e := range sc.excluded[:min(len(sc.excluded), listN)] {
				size, files := ops.HumanBytes(e.bytes), humanize.Comma(e.files)
				if e.partial {
					size, files = "≥"+size, "≥"+files
				}
				p := tilde(e.Path)
				if e.IsDir {
					p += "/"
				}
				out = append(out, []string{"", p, size, files, e.Reason + sDim.Render("  ← ") + originLabel(e.Origin, r.Set, set)})
			}
			lines = append(lines, listTable(width, pathW, []string{"", "PATH", "SIZE", "FILES", "EXCLUDED BY"}, out, sFail))
		}
	}

	lines = append(lines, "")
	if len(set.Exclude) > 0 {
		add("excludes", strings.Join(set.Exclude, "  "))
	}
	pol := sOK.Render("on")
	if !m.cfg.ReadPolicies(set) {
		pol = sWarn.Render("off")
	}
	lines = append(lines, sDim.Render("use .backup.json: ")+pol)
	add("keep", r.Pair.Target.Keep.String())
	add("storage", describeStorage(m.cfg, m.cfg.Storages[r.Storage]))
	if run := r.Run; run != nil {
		if !run.LastSuccess.IsZero() {
			add("last backup", fmt.Sprintf("%s | %s files, %s | stored %s new", Ago(time.Now(), run.LastSuccess),
				humanize.Comma(run.Files), ops.HumanBytes(run.Bytes), ops.HumanBytes(run.NewBytes)))
		}
		if run.LastError != "" {
			add("last error", sFail.Render(run.LastErrorAt.Local().Format("2006-01-02 15:04")+" "+run.LastError))
		}
		if run.Warnings > 0 {
			add("warnings", sWarn.Render(fmt.Sprintf("%d (see `bak snapshots %s` / ask the assistant)", run.Warnings, r.Storage)))
		}
	}
	if vs := m.state.Verify[r.Storage]; vs != nil {
		mark := sOK.Render("✓ ")
		if !vs.OK {
			mark = sFail.Render("✗ ")
		}
		add("last check", mark+vs.At.Local().Format("2006-01-02")+"  "+vs.Summary)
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
		return sAccent.Render("global")
	case "set":
		return sAccent.Render(setName) + sDim.Render(" set")
	case "":
		return sDim.Render("-")
	}
	short := tilde(origin)
	for _, root := range ops.Includes(set) { // "airlineceo/.backup.json" under ~/webapps
		if rel, ok := strings.CutPrefix(origin, root+string(filepath.Separator)); ok {
			short = rel
		}
	}
	return sWarn.Render(short)
}

// listTable renders a borderless Lip Gloss table whose first column holds
// labels (dim), second column paths (pathStyle) and third onwards values.
// Columns have fixed widths (labels 14, paths pathW, SIZE 12, FILES 10), so
// tables drawn with the same pathW line up under each other.
func listTable(width, pathW int, headers []string, rows [][]string, pathStyle lipgloss.Style) string {
	for _, r := range rows {
		r[1] = shortenMiddle(r[1], pathW)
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
