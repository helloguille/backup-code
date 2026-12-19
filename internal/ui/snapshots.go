package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/diff"
	"github.com/helloguille/backup-code/internal/ops"
)

type snapsView struct {
	storage int
	cursor  int
	loading bool
	err     error
	list    bak.Snapshots
	loaded  string // storage the list belongs to

	diffing  bool
	diffText string
	vp       viewport.Model

	browser *snapBrowser // the selected snapshot's files, on the right
	inFiles bool         // the arrows move in the files, not the list
	openSeq int          // debounces opening while the arrows move
}

type snapsLoadedMsg struct {
	storage string
	list    bak.Snapshots
	err     error
}

type diffLoadedMsg struct {
	text string
	err  error
}

func (v *snapsView) resize(w, h int) {
	v.vp = viewport.New(w-2, h-3)
	v.vp.SetContent(v.diffText)
}

func (v *snapsView) current(m *model) string {
	names := m.cfg.StorageNames()
	if len(names) == 0 {
		return ""
	}
	v.storage = (v.storage + len(names)) % len(names)
	return names[v.storage]
}

func (v *snapsView) activate(m *model) tea.Cmd {
	if m.cfg == nil {
		return nil
	}
	st := v.current(m)
	if st == "" || (v.loaded == st && v.err == nil) {
		return nil
	}
	v.loading, v.err, v.list, v.cursor = true, nil, nil, 0
	c := m.cfg
	ctx := m.ctx
	return func() tea.Msg {
		list, err := ops.Snapshots(ctx, c, st)
		return snapsLoadedMsg{storage: st, list: list, err: err}
	}
}

func (v *snapsView) update(m *model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case snapsLoadedMsg:
		if msg.storage != v.current(m) { // a slower answer for the storage shown before
			return nil
		}
		v.loading, v.loaded, v.list, v.err = false, msg.storage, msg.list, msg.err
		v.cursor = min(v.cursor, max(len(v.list)-1, 0))
		return v.reopen(m, 0)
	case snapOpenMsg:
		if msg.seq != v.openSeq || len(v.list) == 0 {
			return nil
		}
		var c tea.Cmd
		v.browser, c = openBrowser(m, v.loaded, v.list[v.cursor], v.list)
		return c
	case browseDirMsg:
		if v.browser != nil && msg.b == v.browser {
			return v.browser.got(m, msg)
		}
		return nil
	case folderSizeMsg:
		if v.browser == msg.b && v.browser.sizes != nil {
			v.browser.sizes[msg.path] = [2]int64{msg.bytes, msg.files}
		}
		return nil
	case restorePlanMsg:
		if b := v.browser; b != nil && b.restore == msg.menu {
			msg.menu.plan = msg.plan
		}
		return nil
	case restoreDoneMsg: // the result goes to the footer, like every other notice
		if b := v.browser; b != nil {
			b.restore = nil
		}
		if msg.err != nil {
			m.flash = sFail.Render("✗ restore failed: " + msg.err.Error())
		} else {
			m.flash = sOK.Render("✓ " + msg.text)
		}
		return nil
	case diffLoadedMsg:
		v.diffText = msg.text
		if msg.err != nil {
			v.diffText = sFail.Render(msg.err.Error())
		}
		v.vp.SetContent(v.diffText)
		v.vp.GotoTop()
		return nil
	case tea.KeyMsg:
		if b := v.browser; b != nil && v.inFiles {
			if msg.String() == "esc" && b.restore == nil { // straight back to the list
				v.inFiles, b.focus = false, false
				return nil
			}
			c, done := b.update(m, msg.String())
			if done { // back past the top: to the list, the files stay
				v.inFiles, b.focus = false, false
			}
			return c
		}
		if v.diffing {
			switch msg.String() {
			case "esc", "backspace", "left", "h":
				v.diffing = false
				return nil
			}
			var c tea.Cmd
			v.vp, c = v.vp.Update(msg)
			return c
		}
		switch msg.String() {
		case "s": // next storage
			v.storage++
			v.loaded = ""
			return v.activate(m)
		case "up", "k":
			if v.cursor > 0 {
				v.cursor--
				return v.reopen(m, 200*time.Millisecond)
			}
		case "down", "j":
			if v.cursor < len(v.list)-1 {
				v.cursor++
				return v.reopen(m, 200*time.Millisecond)
			}
		case "r":
			v.loaded = ""
			return v.activate(m)
		case "enter", "right", "l":
			if len(v.list) == 0 {
				return nil
			}
			if v.browser != nil { // first the snapshot itself, then its files
				v.inFiles, v.browser.focus, v.browser.atHead = true, true, true
			}
			return nil
		case "d":
			if len(v.list) == 0 {
				return nil
			}
			return v.openDiff(m)
		}
	}
	return nil
}

// openDiff compares the selected snapshot with the previous one of its set.
func (v *snapsView) openDiff(m *model) tea.Cmd {
	sn := v.list[v.cursor]
	var prev *bak.Snapshot
	for _, o := range v.list.OfSet(sn.Set) {
		if o.Time.Before(sn.Time) && o.Open == sn.Open {
			prev = o
			break
		}
	}
	v.diffing = true
	v.diffText = m.spin.View() + " comparing…"
	v.vp.SetContent(v.diffText)
	c, st, ctx := m.cfg, v.loaded, m.ctx
	return func() tea.Msg {
		repo, err := ops.OpenSnapshot(ctx, c, st, sn)
		if err != nil {
			return diffLoadedMsg{err: err}
		}
		defer repo.Close()
		var b strings.Builder
		title := fmt.Sprintf("%s  %s  %s", sBold.Render(sn.Set), sn.ID().Str(), sn.Time.Local().Format("2006-01-02 15:04"))
		if prev == nil {
			b.WriteString(title + sDim.Render(": first snapshot of this set, so everything is new") + "\n\n")
			if s := sn.Summary; s != nil {
				fmt.Fprintf(&b, "%d files, %s\n", s.TotalFiles, ops.HumanBytes(s.TotalBytes))
				for _, w := range s.Warnings {
					b.WriteString(sWarn.Render("warning: ") + w + "\n")
				}
			}
			return diffLoadedMsg{text: b.String()}
		}
		b.WriteString(title + sDim.Render(fmt.Sprintf("  compared with %s %s", prev.ID().Str(), prev.Time.Local().Format("2006-01-02 15:04"))) + "\n\n")
		var lines []string
		stats, err := diff.Trees(ctx, repo, prev.Tree, sn.Tree, func(ch diff.Change) {
			p := ch.Path
			if ch.Dir {
				p += "/"
			}
			mark := map[rune]string{diff.Added: sOK.Render("+"), diff.Removed: sFail.Render("−"), diff.Modified: sWarn.Render("~"), diff.TypeChg: sWarn.Render("T")}[ch.Kind]
			lines = append(lines, fmt.Sprintf("%s %s %s", mark, p, sDim.Render(ops.HumanBytes(ch.Size))))
		})
		if err != nil {
			return diffLoadedMsg{err: err}
		}
		fmt.Fprintf(&b, "%s added | %s removed | %s modified   %s\n\n",
			sOK.Render(fmt.Sprint(stats.Added)), sFail.Render(fmt.Sprint(stats.Removed)), sWarn.Render(fmt.Sprint(stats.Modified)),
			sDim.Render("+"+ops.HumanBytes(stats.AddedBytes)+" −"+ops.HumanBytes(stats.RemovedBytes)))
		if len(lines) == 0 {
			b.WriteString(sDim.Render("no changes"))
		}
		b.WriteString(strings.Join(lines, "\n"))
		if s := sn.Summary; s != nil && len(s.Warnings) > 0 {
			b.WriteString("\n\n" + sWarn.Render(fmt.Sprintf("%d warnings during this backup:", len(s.Warnings))) + "\n")
			b.WriteString(strings.Join(s.Warnings, "\n"))
		}
		return diffLoadedMsg{text: b.String()}
	}
}

func (v *snapsView) view(m *model) string {
	if m.cfg == nil {
		return "\n " + sDim.Render("no config")
	}
	if v.diffing {
		return lipgloss.NewStyle().PaddingLeft(1).Render(v.vp.View()) + "\n " + help("↑↓", "scroll", "esc", "back")
	}
	var tabs []string
	for i, n := range m.cfg.StorageNames() {
		if i == v.storage {
			tabs = append(tabs, sTabOn.Render(n))
		} else {
			tabs = append(tabs, sTab.Render(n))
		}
	}
	var b strings.Builder
	b.WriteString("\n " + sDim.Render("storage ") + strings.Join(tabs, "") + "\n\n")
	switch {
	case v.loading:
		b.WriteString(" " + m.spin.View() + sDim.Render(" opening repository…"))
		return b.String()
	case v.err != nil:
		if ok, _ := ops.Available(m.cfg, v.loaded); !ok { // named as everywhere else
			b.WriteString(" " + offlineLabel(v.loaded))
		} else {
			b.WriteString(" " + sFail.Render(v.err.Error()))
		}
		return b.String()
	case len(v.list) == 0:
		b.WriteString(" " + sDim.Render("no snapshots yet"))
		return b.String()
	}

	// Left: the snapshots by date. Right: the selected one, or its files.
	w := m.w - 2
	// Each row: set and how long ago.
	now := time.Now()
	setW, agoW := 0, 0
	for _, sn := range v.list {
		setW = max(setW, len([]rune(sn.Set)))
		agoW = max(agoW, len([]rune(Ago(now, sn.Time))))
	}
	inner := listInner(m.cfg) // the same width as the Overview's sets column
	leftW := inner + 4
	height := m.bodyHeight() - 7
	start := 0
	if v.cursor >= height {
		start = v.cursor - height + 1
	}
	var left []string
	for i := start; i < len(v.list) && i < start+height; i++ {
		sn := v.list[i]
		set, ago := cell(sn.Set, setW), Ago(now, sn.Time) // the ID is in the panel's title
		text := " " + set + "  " + ago
		text += strings.Repeat(" ", max(inner-1-lipgloss.Width(text), 0))
		switch {
		case i == v.cursor && !v.inFiles:
			left = append(left, sAccent.Render("▌")+selRow.Render(text))
		case i == v.cursor: // browsing its files: a quiet mark
			left = append(left, " "+selIdle.Render(text))
		default:
			left = append(left, "  "+set+"  "+sDim.Render(ago))
		}
	}
	rw := w - leftW - 1 - 6
	var right string
	if v.browser != nil {
		right = v.browser.view(m, rw)
	} else {
		right = m.spin.View() + sDim.Render(" opening the snapshot…")
	}
	right = sBox.Width(rw + 4).Height(height).Render(right)
	frame := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFaint).Padding(0, 1)
	leftCol := frame.Width(leftW - 2).Height(lipgloss.Height(right) - 2).Render(strings.Join(left, "\n"))
	leftCol = titledTop(leftCol, "snapshots")
	b.WriteString(indent(lipgloss.JoinHorizontal(lipgloss.Top, leftCol, " ", right), " ") + "\n")
	if v.browser != nil && v.inFiles {
		b.WriteString(" " + v.browser.help())
	} else {
		b.WriteString(" " + help("↑↓", "select", "enter/→", "into its files", "s", "next storage", "d", "list of changes", "r", "refresh"))
	}
	return b.String()
}

type snapOpenMsg struct{ seq int }

// reopen shows the selected snapshot's files after a pause, so moving
// through the list does not open each snapshot on the way.
func (v *snapsView) reopen(m *model, after time.Duration) tea.Cmd {
	v.browser.close()
	v.browser, v.inFiles = nil, false
	v.openSeq++
	if len(v.list) == 0 {
		return nil
	}
	seq := v.openSeq
	if after == 0 {
		return func() tea.Msg { return snapOpenMsg{seq} }
	}
	return tea.Tick(after, func(time.Time) tea.Msg { return snapOpenMsg{seq} })
}
