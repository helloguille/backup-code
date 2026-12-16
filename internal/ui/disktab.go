package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/volume"
)

// diskTab is the Disks tab: it detects mounted disks, refreshing every
// two seconds so a disk plugged in meanwhile appears, and registers the
// ones the user picks (backup-code volume opens the dashboard there).
type diskTab struct {
	step   int // stepPick, stepForm, stepConfirm, stepDone
	disks  []diskRow
	cursor int
	forms  []*volForm
	form   int // current form
	field  int
	err    string
	result []string
	next   []string
	closed bool // registered: the tab starts over with a fresh list
	gen    int  // scan loop generation; older loops stop

	renaming string          // the storage being renamed, while its new name is typed
	newName  textinput.Model // that new name
	changed  string          // the config changed: what to say (the dashboard reloads it)
}

const (
	stepPick = iota
	stepForm
	stepConfirm
	stepDone
)

// isNew reports a disk that can be registered: plugged in, writable, not
// registered yet, not a Time Machine disk.
func (d diskRow) isNew() bool { return d.reason == "" }

type diskRow struct {
	in         volume.Info
	registered string // volume name if already registered
	reason     string // why it cannot be picked
	picked     bool
	media      bool // register as backup media, not as a backup-code destination
	hasRepo    bool // a backup-code repository already exists in <mount>/bak
	offline    bool // registered, not plugged in
	isMedia    bool // registered as backup media
}

// volForm registers one disk. The name is used for both the volume and the
// storage created on it, so there is one name to remember.
type volForm struct {
	disk  diskRow
	media bool
	name  textinput.Model
	path  textinput.Model
}

type diskScanMsg struct {
	gen     int
	rows    []diskRow
	renamed []string // storages renamed after their disk ("old → new")
}

const (
	fName = iota
	fPath
)

func (w *diskTab) init() tea.Cmd { w.gen++; return w.scan(true) }

func (w *diskTab) scan(now bool) tea.Cmd {
	gen := w.gen
	run := func() tea.Msg {
		volume.Forget()
		c, _ := cfg.Load()
		var renamed []string
		if c != nil {
			if renamed = ops.Tidy(c, "dashboard"); len(renamed) > 0 {
				c, _ = cfg.Load()
			}
		}
		var rows []diskRow
		seen := map[string]bool{}
		for _, in := range volume.Mounted() {
			r := diskRow{in: in}
			if c != nil {
				for n, v := range c.Volumes {
					if strings.EqualFold(v.UUID, in.UUID) {
						seen[n] = true
						r.registered = n
						if v.BackupMedia {
							r.isMedia = true
						}
					}
				}
			}
			switch {
			case !in.External:
				continue // the internal disk is never offered
			case r.registered != "":
				r.reason = "registered"
			case in.TimeMachine:
				r.reason = "Time Machine disk"
			case !in.Writable:
				r.reason = "read-only"
			}
			r.hasRepo = false // a repository already there, under this name or the old one
			for _, dir := range []string{cfg.Name, "bak"} {
				if _, err := os.Stat(filepath.Join(in.Mount, dir, "config")); err == nil {
					r.hasRepo = true
				}
			}
			rows = append(rows, r)
		}
		if c != nil { // registered disks that are not plugged in
			var names []string
			for n := range c.Volumes {
				if !seen[n] {
					names = append(names, n)
				}
			}
			sort.Strings(names)
			for _, n := range names {
				v := c.Volumes[n]
				row := diskRow{in: volume.Info{Name: v.Label, UUID: v.UUID}, registered: n,
					reason: "OFFLINE", offline: true, isMedia: v.BackupMedia}
				rows = append(rows, row)
			}
		}
		return diskScanMsg{gen, rows, renamed}
	}
	if now {
		return run
	}
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return run() })
}

func (w *diskTab) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case diskScanMsg:
		if msg.gen != w.gen || w.step != stepPick {
			return nil
		}
		picked := map[string]bool{}
		for _, d := range w.disks {
			picked[d.in.UUID] = d.picked
		}
		w.disks = msg.rows
		media := map[string]bool{}
		for _, d := range w.disks {
			media[d.in.UUID] = d.media
		}
		for i := range w.disks {
			ok := w.disks[i].isNew()
			w.disks[i].picked = picked[w.disks[i].in.UUID] && ok
			w.disks[i].media = media[w.disks[i].in.UUID] && ok
		}
		if w.cursor >= len(w.disks) {
			w.cursor = max(0, len(w.disks)-1)
		}
		return w.scan(false)
	case tea.KeyMsg:
		w.err = ""
		if w.renaming != "" {
			return w.keyRename(msg)
		}
		switch w.step {
		case stepPick:
			return w.keyPick(msg)
		case stepForm:
			return w.keyForm(msg)
		case stepConfirm:
			return w.keyConfirm(msg)
		case stepDone:
			w.closed = true
		}
	}
	return nil
}

func (w *diskTab) keyPick(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "up", "k":
		if w.cursor > 0 {
			w.cursor--
		}
	case "down", "j":
		if w.cursor < len(w.disks)-1 {
			w.cursor++
		}
	case "m":
		if len(w.disks) > 0 {
			d := &w.disks[w.cursor]
			switch {
			case d.reason != "":
				w.err = d.in.Name + ": " + d.reason
			case k.String() == "m": // backup media: remembered, never backed up
				d.media = !d.media
				d.picked = d.media
			default:
				d.picked = !d.picked
				d.media = false
			}
		}
	case "n":
		return w.startRename()
	case "enter":
		w.forms = nil
		for _, d := range w.disks {
			if d.picked {
				w.forms = append(w.forms, newVolForm(d, w.forms))
			}
		}
		if len(w.forms) == 0 {
			if len(w.disks) > 0 && w.disks[w.cursor].isNew() {
				w.disks[w.cursor].picked = true
				return w.keyPick(k)
			}
			w.err = "select a disk with space first"
			return nil
		}
		w.step, w.form, w.field = stepForm, 0, fName
		return w.focus()
	}
	return nil
}

var nameRE = regexp.MustCompile(`[^a-z0-9-]+`)

func slug(s string) string {
	s = strings.Trim(nameRE.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		s = "disk"
	}
	return s
}

// diskName is what a new disk is called in backup-code: its own name, with -2,
// -3, … only when that name is taken.
func diskName(label string, others []*volForm) string {
	base := label
	if cfg.NameProblem(base) != "" {
		base = slug(label)
	}
	c, _ := cfg.Load()
	taken := func(n string) bool {
		for _, f := range others {
			if f.name.Value() == n {
				return true
			}
		}
		return c != nil && (c.Volumes[n] != nil || c.Storages[n] != nil)
	}
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}

func newVolForm(d diskRow, others []*volForm) *volForm {
	f := &volForm{disk: d, media: d.media}
	mk := func(val string) textinput.Model {
		t := textinput.New()
		t.Prompt = ""
		t.SetValue(val)
		t.CharLimit = 40
		t.Width = 24
		return t
	}
	f.name = mk(diskName(d.in.Name, others))
	f.path = mk(cfg.Name)
	return f
}

func (w *diskTab) fields() []int {
	if w.forms[w.form].media {
		return []int{fName}
	}
	return []int{fName, fPath}
}

func (w *diskTab) focus() tea.Cmd {
	f := w.forms[w.form]
	f.name.Blur()
	f.path.Blur()
	switch w.field {
	case fName:
		return f.name.Focus()
	case fPath:
		return f.path.Focus()
	}
	return nil
}

func (w *diskTab) keyForm(k tea.KeyMsg) tea.Cmd {
	f := w.forms[w.form]
	fields := w.fields()
	idx := 0
	for i, x := range fields {
		if x == w.field {
			idx = i
		}
	}
	switch k.String() {
	case "esc":
		if w.form > 0 {
			w.form--
			w.field = fName
		} else {
			w.step = stepPick
		}
		return w.focus()
	case "up", "shift+tab":
		if idx > 0 {
			w.field = fields[idx-1]
		}
		return w.focus()
	case "down", "tab":
		if idx < len(fields)-1 {
			w.field = fields[idx+1]
		}
		return w.focus()
	case "enter":
		if idx < len(fields)-1 {
			w.field = fields[idx+1]
			return w.focus()
		}
		if err := w.validate(w.form); err != nil {
			w.err = err.Error()
			return nil
		}
		if w.form < len(w.forms)-1 {
			w.form++
			w.field = fName
			return w.focus()
		}
		w.step = stepConfirm
		return nil
	}
	var c tea.Cmd
	switch w.field {
	case fName:
		f.name, c = f.name.Update(k)
	case fPath:
		f.path, c = f.path.Update(k)
	}
	return c
}

func (w *diskTab) validate(i int) error {
	c, _ := cfg.Load()
	f := w.forms[i]
	name := f.name.Value()
	if p := cfg.NameProblem(name); p != "" {
		return fmt.Errorf("name %q: %s", name, p)
	}
	if c != nil && (c.Volumes[name] != nil || (!f.media && c.Storages[name] != nil)) {
		return fmt.Errorf("the name %q is already used", name)
	}
	for j, o := range w.forms {
		if j < i && o.name.Value() == name {
			return fmt.Errorf("two disks named %q", name)
		}
	}
	if f.media {
		return nil
	}
	p := strings.Trim(f.path.Value(), "/")
	if p == "" || strings.Contains(p, "..") {
		return errors.New("folder must be a path inside the disk, like backup-code")
	}
	return nil
}

func (w *diskTab) keyConfirm(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc", "n":
		w.step = stepForm
		w.form = len(w.forms) - 1
		return w.focus()
	case "enter", "y":
		if err := w.save(); err != nil {
			w.err = err.Error()
			return nil
		}
		w.step = stepDone
	}
	return nil
}

// save re-reads the config (it may have changed meanwhile) and adds everything at once.
func (w *diskTab) save() error {
	c, err := cfg.Load()
	if err != nil {
		if _, statErr := os.Stat(cfg.Path()); statErr == nil {
			return err // exists but is broken: do not overwrite it
		}
		c = &cfg.Config{Storages: map[string]*cfg.Storage{}, Sets: map[string]*cfg.Set{}}
	}
	if c.Volumes == nil {
		c.Volumes = map[string]*cfg.Volume{}
	}
	if c.Storages == nil {
		c.Storages = map[string]*cfg.Storage{}
	}
	w.result, w.next = nil, nil
	for _, f := range w.forms { // one name: a name other than the disk's renames the disk
		if in := f.disk.in; f.name.Value() != in.Name {
			if err := volume.Rename(in.Mount, f.name.Value()); err != nil {
				return fmt.Errorf("%s: %w (keep its name, or rename it in Finder first)", in.Name, err)
			}
			f.disk.in.Name = f.name.Value()
		}
	}
	for _, f := range w.forms {
		in := f.disk.in
		name := f.name.Value()
		c.Volumes[name] = &cfg.Volume{UUID: in.UUID, Label: in.Name, Size: in.Size, Added: time.Now(), BackupMedia: f.media}
		if f.media {
			w.result = append(w.result, fmt.Sprintf("%s  ← %s (%s): backup media, never backed up", name, in.Name, ops.HumanBytes(in.Size)))
			continue
		}
		p := strings.Trim(f.path.Value(), "/")
		c.Storages[name] = &cfg.Storage{Type: "local", Volume: name, Path: p}
		line := fmt.Sprintf("%s  ← %s/%s (%s)", name, in.Name, p, ops.HumanBytes(in.Size))
		if f.disk.hasRepo && p == cfg.Name {
			w.next = append(w.next, fmt.Sprintf("backup-code init is not needed for %s: it already holds a backup-code repository", name))
		} else {
			w.next = append(w.next, "backup-code init "+name)
		}
		w.result = append(w.result, line)
	}
	if err := cfg.Save(c); err != nil {
		return err
	}
	if len(w.next) > 0 {
		w.next = append(w.next, "then add the storages to a set's targets (backup-code config, or ask the assistant)")
	}
	return nil
}

func (w *diskTab) view(width int) string {
	var b strings.Builder
	switch w.step {
	case stepForm:
		f := w.forms[w.form]
		b.WriteString(sBold.Render(fmt.Sprintf("Register %s", f.disk.in.Name)) +
			sDim.Render(fmt.Sprintf("  (%d of %d)  uuid %s", w.form+1, len(w.forms), f.disk.in.UUID)) + "\n\n")
		row := func(field int, label, value string) {
			mark := "  "
			if w.field == field {
				mark = sAccent.Render("› ")
			}
			b.WriteString(mark + sDim.Render(cell(label, 18)) + value + "\n")
		}
		if f.media {
			row(fName, "name", f.name.View())
			b.WriteString("\n  " + sDim.Render("Backup media: backup-code remembers this disk and never backs it up or suggests it.") + "\n")
		} else {
			row(fName, "name", f.name.View())
			row(fPath, "folder on disk", f.path.View())
		}
		b.WriteString("\n " + help("↑↓", "field", "enter", "next", "esc", "back"))
	case stepConfirm:
		b.WriteString(sBold.Render("Add to "+cfg.Path()) + "\n\n")
		for _, f := range w.forms {
			if f.media {
				b.WriteString("  " + sBold.Render(f.name.Value()) + sDim.Render(fmt.Sprintf(" = %s, backup media  (uuid %s)", f.disk.in.Name, f.disk.in.UUID)) + "\n")
				continue
			}
			b.WriteString("  " + sBold.Render(f.name.Value()) + sDim.Render(fmt.Sprintf(" → %s/%s  (uuid %s)",
				f.disk.in.Name, strings.Trim(f.path.Value(), "/"), f.disk.in.UUID)) + "\n")
		}
		b.WriteString("\n  " + sDim.Render("Only the config changes. Nothing is written to the disks yet.") + "\n")
		b.WriteString("\n " + help("enter", "save", "esc", "back"))
	case stepDone:
		b.WriteString(sOK.Render("✓ Saved") + "\n\n")
		for _, r := range w.result {
			b.WriteString("  " + r + "\n")
		}
		if len(w.next) > 0 {
			b.WriteString("\n" + sBold.Render("Next") + "\n")
			for _, n := range w.next {
				b.WriteString("  " + sAccent.Render(n) + "\n")
			}
		}
		b.WriteString("\n " + help("any key", "continue"))
	}
	if w.err != "" {
		b.WriteString("\n\n " + sFail.Render(w.err))
	}
	return b.String()
}

// startRename asks for a new name for the storage on the selected disk.
// The disk is renamed with it, so the two never differ.
func (w *diskTab) startRename() tea.Cmd {
	if len(w.disks) == 0 {
		return nil
	}
	d := w.disks[w.cursor]
	c, _ := cfg.Load()
	storage := ""
	if c != nil {
		storage = ops.StorageOn(c, d.registered)
	}
	switch {
	case d.registered == "":
		w.err = "register it first (enter): it keeps its own name"
		return nil
	case storage == "":
		w.err = "rename it in Finder: backup-code follows its new name"
		return nil
	case d.offline:
		w.err = "plug it in to rename it: the disk's name changes too"
		return nil
	}
	w.renaming = storage
	w.newName = textinput.New()
	w.newName.Prompt = ""
	w.newName.CharLimit = 64
	w.newName.Width = 32
	w.newName.SetValue(storage)
	w.newName.CursorEnd()
	return w.newName.Focus()
}

func (w *diskTab) keyRename(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		w.renaming = ""
		return nil
	case "enter":
		old, name := w.renaming, strings.TrimSpace(w.newName.Value())
		c, err := cfg.Load()
		if err == nil {
			err = ops.RenameStorage(c, old, name)
		}
		if err != nil {
			w.err = err.Error()
			return nil
		}
		ops.Journal("dashboard", "storage %s renamed %s", old, name)
		w.renaming, w.changed = "", "✓ "+old+" is now "+name+", the disk too"
		return w.scan(true)
	}
	var cmd tea.Cmd
	w.newName, cmd = w.newName.Update(k)
	return cmd
}
