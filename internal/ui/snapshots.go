package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/helloguille/bak/internal/bak"
	"github.com/helloguille/bak/internal/diff"
	"github.com/helloguille/bak/internal/ops"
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

	browser *snapBrowser // browsing a snapshot's files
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
		repo, err := ops.Open(ctx, c, st)
		if err != nil {
			return snapsLoadedMsg{storage: st, err: err}
		}
		defer repo.Close()
		list, err := repo.Snapshots(ctx)
		return snapsLoadedMsg{storage: st, list: list, err: err}
	}
}

func (v *snapsView) update(m *model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case snapsLoadedMsg:
		v.loading, v.loaded, v.list, v.err = false, msg.storage, msg.list, msg.err
		return nil
	case browseDirMsg:
		if v.browser != nil {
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
		if b := v.browser; b != nil {
			c, done := b.update(m, msg.String())
			if done {
				b.close()
				v.browser = nil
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
		case "left", "h":
			v.storage--
			v.loaded = ""
			return v.activate(m)
		case "right", "l":
			v.storage++
			v.loaded = ""
			return v.activate(m)
		case "up", "k":
			if v.cursor > 0 {
				v.cursor--
			}
		case "down", "j":
			if v.cursor < len(v.list)-1 {
				v.cursor++
			}
		case "r":
			v.loaded = ""
			return v.activate(m)
		case "enter":
			if len(v.list) == 0 {
				return nil
			}
			var c tea.Cmd
			v.browser, c = openBrowser(m, v.loaded, v.list[v.cursor], v.list)
			return c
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
		if o.Time.Before(sn.Time) {
			prev = o
			break
		}
	}
	v.diffing = true
	v.diffText = m.spin.View() + " comparing…"
	v.vp.SetContent(v.diffText)
	c, st, ctx := m.cfg, v.loaded, m.ctx
	return func() tea.Msg {
		repo, err := ops.Open(ctx, c, st)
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
	if v.browser != nil {
		return "\n" + v.browser.view(m)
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
	case v.err != nil:
		b.WriteString(" " + sFail.Render(v.err.Error()))
	case len(v.list) == 0:
		b.WriteString(" " + sDim.Render("no snapshots yet"))
	default:
		w := m.w - 2
		b.WriteString(" " + sHeader.Render(cell("ID", 10)+cell("TIME", 18)+cell("SET", 14)+cell("FILES", 9)+cell("SIZE", 11)+"STORED") + "\n")
		height := m.bodyHeight() - 7
		start := 0
		if v.cursor >= height {
			start = v.cursor - height + 1
		}
		for i := start; i < len(v.list) && i < start+height; i++ {
			sn := v.list[i]
			files, size, added := "", "", ""
			if s := sn.Summary; s != nil {
				files, size, added = fmt.Sprint(s.TotalFiles), ops.HumanBytes(s.TotalBytes), "+"+ops.HumanBytes(s.BytesAdded)
				if len(s.Warnings) > 0 {
					added += sWarn.Render(fmt.Sprintf("  %d warnings", len(s.Warnings)))
				}
			}
			line := cell(sAccent.Render(sn.ID().Str()), 10) + cell(sn.Time.Local().Format("2006-01-02 15:04"), 18) + cell(sBold.Render(sn.Set), 14) +
				cell(files, 9) + cell(size, 11) + sDim.Render(added)
			if i == v.cursor {
				line = sSelected.Render(cell(line, w))
			}
			b.WriteString(" " + line + "\n")
		}
	}
	b.WriteString("\n\n " + help("←→", "storage", "↑↓", "select", "enter", "browse files", "d", "list of changes", "r", "refresh"))
	return b.String()
}
