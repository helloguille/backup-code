package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/helloguille/backup-code/internal/ops"
)

// disksView is the Disks tab in the layout of Overview and Snapshots: the
// disks in a framed column on the left, the selected one on the right.
func (m *model) disksView() string {
	w := m.disks
	var b strings.Builder
	b.WriteString("\n")
	if m.cfg == nil {
		b.WriteString(" " + sFail.Render("The config does not load.") + sDim.Render(" Fix it in Plan (tab "+tabKey(tabPlan)+")") + "\n")
		return b.String()
	}
	if len(w.disks) == 0 {
		b.WriteString(" " + sDim.Render("No external disks are mounted.") + "\n")
		return b.String()
	}
	var fresh []string // plugged in, not registered yet
	for _, d := range w.disks {
		if d.isNew() {
			fresh = append(fresh, d.in.Name)
		}
	}
	if len(fresh) > 0 {
		what := "1 new disk: "
		if len(fresh) > 1 {
			what = fmt.Sprintf("%d new disks: ", len(fresh))
		}
		b.WriteString(" " + sAccent.Render("● ") + what + sBold.Render(strings.Join(fresh, ", ")) +
			sDim.Render(" | select one and press ") + sKey.Render("enter") + sDim.Render(" to register it, or ") +
			sKey.Render("m") + sDim.Render(" if it holds backups") + "\n\n")
	}
	inner := listInner(m.cfg)
	leftW := inner + 4
	var left []string
	for i, d := range w.disks {
		tag := "" // in the list only what needs a look: new or offline
		if d.isNew() || d.offline {
			tag = diskBadge(d)
		}
		tw := lipgloss.Width(tag)
		text := ansi.Truncate(" "+d.in.Name, inner-1-tw-1, "…") // a space before the badge
		text += strings.Repeat(" ", max(inner-1-tw-lipgloss.Width(text), 0))
		switch {
		case i == w.cursor:
			left = append(left, sAccent.Render("▌")+selRow.Render(text)+tag)
		case d.isMedia:
			left = append(left, " "+sDim.Render(text)+tag)
		default:
			left = append(left, " "+text+tag)
		}
	}
	rw := m.w - 2 - leftW - 1 - 6
	right := sBox.Width(rw + 4).Render(m.diskDetail(w.disks[w.cursor], rw))
	frame := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFaint).Padding(0, 1)
	leftCol := frame.Width(leftW - 2).Height(lipgloss.Height(right) - 2).Render(strings.Join(left, "\n"))
	leftCol = titledTop(leftCol, "disks")
	b.WriteString(indent(lipgloss.JoinHorizontal(lipgloss.Top, leftCol, " ", right), " ") + "\n")
	if w.err != "" {
		b.WriteString(" " + sFail.Render(w.err) + "\n")
	}
	d := w.disks[w.cursor]
	if w.renaming != "" {
		b.WriteString(" " + sDim.Render("new name for storage and disk ") + w.newName.View() + "   " + help("enter", "rename both", "esc", "cancel"))
		return b.String()
	}
	if d.isNew() { // not registered yet
		b.WriteString(" " + help("↑↓", "select", "enter", "register it for backups", "m", "it holds backups (never back it up)"))
	} else if d.registered != "" && !d.isMedia {
		b.WriteString(" " + help("↑↓", "select", "n", "rename (storage and disk)"))
	} else {
		b.WriteString(" " + help("↑↓", "select"))
	}
	return b.String()
}

// diskBadge says what a disk is to backup-code, in the words of the other tabs.
func diskBadge(d diskRow) string {
	switch {
	case d.offline:
		return offlineBadge()
	case d.isMedia || d.media:
		return badge("BACKUP MEDIA", cGrey)
	case d.registered != "":
		return badge("CONNECTED", cOK)
	case d.picked:
		return badge("FOR BACKUPS", cAccent)
	}
	return badge("NEW", cAccent)
}

// diskDetail describes one disk: what it is, its space, what is backed up
// to it, and how backup-code recognises it.
func (m *model) diskDetail(d diskRow, width int) string {
	var lines []string
	add := func(k, v string) { lines = append(lines, sDim.Render(cell(k, 14))+v) }
	storage := ops.StorageOn(m.cfg, d.registered)
	head := diskBadge(d) + "  "
	if storage != "" { // named the way Overview names it; the disk has the same name
		head += sDim.Render("storage ") + sBold.Render(storage)
	} else {
		head += sDim.Render("disk ") + sBold.Render(d.in.Name)
		if d.registered == "" {
			head += sDim.Render("  not registered")
		}
	}
	lines = append(lines, head, "")

	if !d.offline {
		lines = append(lines, sectionHead("space", "", width))
		used := d.in.Size - d.in.Free
		pct := 0
		if d.in.Size > 0 {
			pct = int(used * 100 / d.in.Size)
		}
		add("free", ops.HumanBytes(d.in.Free)+sDim.Render(fmt.Sprintf("  of %s (%d%% used)", ops.HumanBytes(d.in.Size), pct)))
		lines = append(lines, "")
	}

	lines = append(lines, sectionHead("backups", "", width))
	switch {
	case d.isMedia || d.media:
		add("none", sDim.Render("it holds backups made elsewhere; backup-code never backs it up"))
	case d.registered == "":
		add("none", sDim.Render("register it (enter) to back up to it"))
		if d.hasRepo {
			add("found", sWarn.Render("a backup-code repository in "+tilde(d.in.Mount)+"/bak"))
		}
	default:
		now := time.Now()
		pairs := m.cfg.Pairs()
		sort.Slice(pairs, func(i, j int) bool { return pairs[i].Set < pairs[j].Set })
		n := 0
		for _, p := range pairs {
			if s := m.cfg.Storages[p.Storage]; s == nil || s.Volume != d.registered || d.registered == "" {
				continue
			}
			n++
			last := sDim.Render("never")
			if run := m.state.Runs[p.Key()]; run != nil && !run.LastSuccess.IsZero() {
				last = Ago(now, run.LastSuccess)
			}
			if m.cfg.Sets[p.Set].Open() {
				last += sDim.Render(" | ") + sWarn.Render("unencrypted")
			}
			add(p.Set, last)
		}
		if n == 0 {
			add("none yet", sDim.Render("add storage "+storage+" to a set's targets"))
		}
		if s := m.cfg.Storages[storage]; s != nil && !d.offline {
			if p, err := ops.LocalPath(m.cfg, s); err == nil {
				add("folder", tilde(p))
			}
		}
	}
	lines = append(lines, "")

	lines = append(lines, sectionHead("disk", "", width))
	if d.offline {
		add("mounted", sDim.Render("no (plug it in and it is found by its uuid)"))
	} else {
		add("mounted", tilde(d.in.Mount))
	}
	add("uuid", sDim.Render(d.in.UUID))
	if v := m.cfg.Volumes[d.registered]; v != nil {
		if !v.Added.IsZero() {
			add("registered", v.Added.Local().Format("2006-01-02"))
		}
		if v.Note != "" {
			add("note", v.Note)
		}
	}
	return strings.Join(lines, "\n")
}
