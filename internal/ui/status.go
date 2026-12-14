package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/table"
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
	cursor int
	closed bool        // details panel hidden (it is open by default)
	sets   table.Model // the set → storage list (Bubbles table)
}

// setTable returns the Bubbles table of sets, created on first use.
func (v *statusView) setTable() *table.Model {
	if v.sets.Columns() == nil {
		st := table.DefaultStyles()
		st.Header = sHeader.Padding(0, 1).BorderStyle(lipgloss.NormalBorder()).BorderBottom(true).BorderForeground(cFaint)
		st.Cell = lipgloss.NewStyle().Padding(0, 1)
		st.Selected = lipgloss.NewStyle().Bold(true).Foreground(cText).Background(cAccentBg)
		v.sets = table.New(table.WithStyles(st), table.WithFocused(true))
	}
	return &v.sets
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
	switch k.String() {
	case "up", "k":
		v.setTable().MoveUp(1)
		v.cursor = v.sets.Cursor()
	case "down", "j":
		v.setTable().MoveDown(1)
		v.cursor = v.sets.Cursor()
	case "enter", " ":
		v.closed = !v.closed
	case "esc":
		v.closed = true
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
	if m.cfgErr != nil {
		return "\n " + sFail.Render("Config problem") + "\n\n " + strings.ReplaceAll(m.cfgErr.Error(), "\n", "\n ") +
			"\n\n " + sDim.Render("Fix it with `bak config`, or ask the assistant (tab 4) to write one with you.")
	}
	banner := ""
	if n := newDisks(m.cfg); n != "" {
		banner = "\n " + sAccent.Render("● ") + n + sDim.Render("  — press ") + sKey.Render("v") + sDim.Render(" to register") + "\n"
	}
	rows := Rows(m.cfg, m.state, time.Now())
	if len(rows) == 0 {
		return banner + "\n " + sDim.Render("No sets configured yet. Ask the assistant (tab 4) or run `bak config`.")
	}
	if v.cursor >= len(rows) {
		v.cursor = len(rows) - 1
	}
	w := m.w - 2
	setW, stW := 6, 7
	for _, r := range rows {
		setW, stW = max(setW, len(r.Set)), max(stW, len(r.Storage))
	}
	cols := []table.Column{{Title: "", Width: 3}, {Title: "SET", Width: setW}, {Title: "STORAGE", Width: stW},
		{Title: "EVERY", Width: 8}, {Title: "LAST OK", Width: 10}, {Title: "NEXT", Width: 9},
		{Title: "SIZE", Width: 10}, {Title: "FILES", Width: 8}}
	used := 0
	for _, c := range cols {
		used += c.Width + 2 // cell padding
	}
	cols = append(cols, table.Column{Title: "STATUS", Width: max(w-used-2, 10)})
	var trows []table.Row
	for i, r := range rows {
		size, files := m.scanCells(r.Set)
		mark := "  " // the selected row also gets a pointer, not only a highlight
		if i == v.cursor {
			mark = "▸ "
		}
		trows = append(trows, table.Row{mark + healthIcon(r.Health), r.Set, r.Storage, r.Schedule, r.LastOK, r.Next, size, files, r.Status})
	}
	t := v.setTable()
	t.SetColumns(cols)
	t.SetRows(trows)
	t.SetWidth(w)
	t.SetHeight(len(trows) + 2)
	t.SetCursor(v.cursor)

	var b strings.Builder
	b.WriteString(banner)
	b.WriteString("\n" + indent(t.View(), " ") + "\n")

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
	toggle := "hide details"
	if v.closed {
		toggle = "details"
	}
	b.WriteString("\n " + help("↑↓", "select", "enter", toggle, "b", "back up", "B", "all due", "c", "check", "p", "prune", "r", "rescan", "v", "disks"))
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
		add("backs up", strings.Join(set.Include, ", "))
		lines = append(lines, "", sDim.Render("Measuring what this set would back up, with your excludes and .backup.json policies…"))
	} else {
		total := fmt.Sprintf("%s in %s files", sBold.Render(ops.HumanBytes(sc.bytes)), humanize.Comma(sc.files))
		if sc.truncated {
			total += sWarn.Render("  (scan stopped early: at least this much)")
		}
		add("backs up", total)
		// Included: the include folders, then the biggest folders inside.
		var in [][]string
		for _, d := range sc.roots {
			in = append(in, []string{"", tilde(d.Path), ops.HumanBytes(d.Bytes), humanize.Comma(d.Files)})
		}
		n := min(len(sc.largest), listN)
		for i, d := range sc.largest[:n] {
			label := ""
			if i == 0 {
				label = "by folder"
			}
			in = append(in, []string{label, tilde(d.Path), ops.HumanBytes(d.Bytes), humanize.Comma(d.Files)})
		}
		if more := len(sc.largest) - n; more > 0 {
			in = append(in, []string{"", fmt.Sprintf("+ %d smaller folders", more), "", ""})
		}
		lines = append(lines, listTable(width, []string{"", "PATH", "SIZE", "FILES"}, in, sOK))

		if len(sc.excluded) > 0 {
			lines = append(lines, "")
			var skipped int64
			for _, e := range sc.excluded {
				skipped += e.bytes
			}
			add("left out", fmt.Sprintf("%s items, at least %s", humanize.Comma(sc.exclCount), ops.HumanBytes(skipped)))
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
			lines = append(lines, listTable(width, []string{"", "PATH", "SIZE", "FILES", "EXCLUDED BY"}, out, sFail))
		}
	}

	lines = append(lines, "")
	if len(set.Exclude) > 0 {
		add("excludes", strings.Join(set.Exclude, "  "))
	}
	pol := sOK.Render("on") + sDim.Render(" — .backup.json files in every folder are applied")
	if !m.cfg.ReadPolicies(set) {
		pol = sWarn.Render("off") + sDim.Render(" — .backup.json files are ignored")
	}
	add("policies", pol)
	add("keep", r.Pair.Target.Keep.String())
	add("storage", describeStorage(m.cfg, m.cfg.Storages[r.Storage]))
	if run := r.Run; run != nil {
		if !run.LastSuccess.IsZero() {
			add("last backup", fmt.Sprintf("%s · %d files, %s · stored %s new · snapshot %s", run.LastSuccess.Local().Format("2006-01-02 15:04"),
				run.Files, ops.HumanBytes(run.Bytes), ops.HumanBytes(run.NewBytes), run.LastSnapshot))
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
			return fmt.Sprintf("disk %s (%s) — %s", s.Volume, c.Volumes[s.Volume].Label, where)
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
		return sDim.Render("—")
	}
	short := tilde(origin)
	for _, root := range ops.Includes(set) { // "airlineceo/.backup.json" under ~/webapps
		if rel, ok := strings.CutPrefix(origin, root+"/"); ok {
			short = rel
		}
	}
	return sWarn.Render(short)
}

// listTable renders a borderless Lip Gloss table whose first column holds
// labels (dim), second column paths (pathStyle) and third onwards values.
// It fits width: the widest column gives way first, cut rather than wrapped.
func listTable(width int, headers []string, rows [][]string, pathStyle lipgloss.Style) string {
	mk := func() *ltable.Table {
		return ltable.New().
			Border(lipgloss.HiddenBorder()).
			BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
			BorderColumn(false).BorderHeader(false).
			Wrap(false).
			Headers(headers...).Rows(rows...).
			StyleFunc(func(row, col int) lipgloss.Style {
				st := lipgloss.NewStyle().PaddingRight(2)
				switch {
				case col == 0:
					st = st.Width(14).Foreground(cDim) // labels: "by folder", lined up with the panel's labels
				case row == ltable.HeaderRow:
					st = st.Inherit(sHeader)
				case col == 1 && strings.HasPrefix(rows[row][1], "+ "):
					st = st.Foreground(cDim)
				case col == 1:
					st = st.Inherit(pathStyle)
				case col == 3:
					st = st.Foreground(cDim)
				}
				return st
			})
	}
	t := mk()
	if lipgloss.Width(t.String()) > width {
		t = mk().Width(width)
	}
	return t.String()
}

// healthIcon is a plain-text health mark (table cells are plain text).
func healthIcon(h health) string {
	switch h {
	case healthOK:
		return "✓"
	case healthDue:
		return "•"
	case healthWarn:
		return "!"
	case healthFail:
		return "✗"
	}
	return "·"
}

// indent prefixes every line of s.
func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}
