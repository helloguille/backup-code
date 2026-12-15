package ui

import (
	"context"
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
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ops"
	"github.com/helloguille/bak/internal/volume"
)

// volWizard detects mounted disks and registers the ones the user picks.
// It refreshes every two seconds, so a disk plugged in meanwhile appears.
// It is used standalone (bak volume detect) and inside the dashboard (v).
type volWizard struct {
	step   int // stepPick, stepForm, stepConfirm, stepDone
	disks  []diskRow
	cursor int
	forms  []*volForm
	form   int // current form
	field  int
	err    string
	result []string
	next   []string
	closed bool
	inTab  bool // shown as the dashboard's Disks tab: nothing to close
	gen    int  // scan loop generation; older loops stop
}

const (
	stepPick = iota
	stepForm
	stepConfirm
	stepDone
)

type diskRow struct {
	in         volume.Info
	registered string // volume name if already registered
	reason     string // why it cannot be picked
	picked     bool
	media      bool      // register as backup media, not as a bak destination
	hasRepo    bool      // a bak repository already exists in <mount>/bak
	sets       []string  // sets backed up to a storage on it
	last       time.Time // their last good backup there
	offline    bool      // registered, not plugged in
	isMedia    bool      // registered as backup media
}

// diskUses gives the sets backed up to the storages on a registered
// volume and when the last of them succeeded.
func diskUses(c *cfg.Config, st *cfg.State, volName string) (sets []string, last time.Time) {
	for _, p := range c.Pairs() {
		if s := c.Storages[p.Storage]; s == nil || s.Volume != volName {
			continue
		}
		sets = append(sets, p.Set)
		if st != nil {
			if r := st.Runs[p.Key()]; r != nil && r.LastSuccess.After(last) {
				last = r.LastSuccess
			}
		}
	}
	return sets, last
}

// volForm registers one disk. The name is used for both the volume and the
// storage created on it, so there is one name to remember.
type volForm struct {
	disk  diskRow
	media bool
	name  textinput.Model
	path  textinput.Model
}

type wizScanMsg struct {
	gen  int
	rows []diskRow
}

const (
	fName = iota
	fPath
)

func newVolWizard() *volWizard { return &volWizard{} }

func (w *volWizard) init() tea.Cmd { w.gen++; return w.scan(true) }

func (w *volWizard) scan(now bool) tea.Cmd {
	gen := w.gen
	run := func() tea.Msg {
		volume.Forget()
		c, _ := cfg.Load()
		st, _ := cfg.LoadState()
		var rows []diskRow
		seen := map[string]bool{}
		for _, in := range volume.Mounted() {
			r := diskRow{in: in}
			if c != nil {
				for n, v := range c.Volumes {
					if strings.EqualFold(v.UUID, in.UUID) {
						seen[n] = true
						r.sets, r.last = diskUses(c, st, n)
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
			_, err := os.Stat(filepath.Join(in.Mount, "bak", "config"))
			r.hasRepo = err == nil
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
					reason: "not connected", offline: true, isMedia: v.BackupMedia}
				row.sets, row.last = diskUses(c, st, n)
				rows = append(rows, row)
			}
		}
		return wizScanMsg{gen, rows}
	}
	if now {
		return run
	}
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return run() })
}

func (w *volWizard) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case wizScanMsg:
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
			ok := w.disks[i].reason == ""
			w.disks[i].picked = picked[w.disks[i].in.UUID] && ok
			w.disks[i].media = media[w.disks[i].in.UUID] && ok
		}
		if w.cursor >= len(w.disks) {
			w.cursor = max(0, len(w.disks)-1)
		}
		return w.scan(false)
	case tea.KeyMsg:
		w.err = ""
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

func (w *volWizard) keyPick(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "up", "k":
		if w.cursor > 0 {
			w.cursor--
		}
	case "down", "j":
		if w.cursor < len(w.disks)-1 {
			w.cursor++
		}
	case " ", "x", "m":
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
	case "esc", "q":
		w.closed = !w.inTab
	case "enter":
		w.forms = nil
		for _, d := range w.disks {
			if d.picked {
				w.forms = append(w.forms, newVolForm(d))
			}
		}
		if len(w.forms) == 0 {
			if len(w.disks) > 0 && w.disks[w.cursor].reason == "" {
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

func newVolForm(d diskRow) *volForm {
	f := &volForm{disk: d, media: d.media}
	mk := func(val string) textinput.Model {
		t := textinput.New()
		t.Prompt = ""
		t.SetValue(val)
		t.CharLimit = 40
		t.Width = 24
		return t
	}
	f.name = mk(slug(d.in.Name))
	f.path = mk("bak")
	return f
}

func (w *volWizard) fields() []int {
	if w.forms[w.form].media {
		return []int{fName}
	}
	return []int{fName, fPath}
}

func (w *volWizard) focus() tea.Cmd {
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

func (w *volWizard) keyForm(k tea.KeyMsg) tea.Cmd {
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

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func (w *volWizard) validate(i int) error {
	c, _ := cfg.Load()
	f := w.forms[i]
	name := f.name.Value()
	if !validName.MatchString(name) {
		return fmt.Errorf("volume name %q: use lowercase letters, digits and -", name)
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
		return errors.New("folder must be a path inside the disk, like bak")
	}
	return nil
}

func (w *volWizard) keyConfirm(k tea.KeyMsg) tea.Cmd {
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
func (w *volWizard) save() error {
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
		if f.disk.hasRepo && p == "bak" {
			w.next = append(w.next, fmt.Sprintf("bak init is not needed for %s: it already holds a bak repository", name))
		} else {
			w.next = append(w.next, "bak init "+name)
		}
		w.result = append(w.result, line)
	}
	if err := cfg.Save(c); err != nil {
		return err
	}
	if len(w.next) > 0 {
		w.next = append(w.next, "then add the storages to a set's targets (bak config, or ask the assistant)")
	}
	return nil
}

func (w *volWizard) view(width int) string {
	var b strings.Builder
	switch w.step {
	case stepPick:
		b.WriteString(sBold.Render("Disks") + sDim.Render(": plug one in and it appears here") + "\n\n")
		if len(w.disks) == 0 {
			b.WriteString(sDim.Render("  No external disks are mounted.") + "\n")
		} else {
			b.WriteString("      " + sHeader.Render(cell("DISK", 20)+" "+cell("FREE", 12)+cell("SIZE", 12)+cell("REGISTERED AS", 20)+cell("SETS", 32)+cell("LAST BACKUP", 14)+"STATUS") + "\n")
		}
		for i, d := range w.disks {
			box := sDim.Render("[ ]")
			status := sOK.Render("new")
			switch {
			case d.media:
				box, status = sWarn.Render("[m]"), sWarn.Render("backup media: remember it, never back it up")
			case d.picked:
				box, status = sAccent.Render("[✓]"), sAccent.Render("store bak backups here")
			}
			name := ""
			if d.registered != "" {
				name = d.registered
			}
			if d.reason != "" {
				box = sDim.Render(" · ")
				switch {
				case d.offline:
					status = sWarn.Render("not connected")
				case d.isMedia:
					status = sDim.Render("backup media")
				case d.reason == "registered":
					status = sOK.Render("connected")
				default:
					status = sDim.Render(d.reason)
				}
			}
			if d.hasRepo && d.registered == "" {
				status += sWarn.Render("  | has a bak repository")
			}
			free, size := ops.HumanBytes(d.in.Free), ops.HumanBytes(d.in.Size)
			if d.offline {
				free, size = "", ""
			}
			sets, last := strings.Join(d.sets, ", "), ""
			switch {
			case d.isMedia:
				sets = sDim.Render("-")
			case d.registered != "" && len(d.sets) == 0:
				sets = sDim.Render("none yet")
			}
			if !d.last.IsZero() {
				last = Ago(time.Now(), d.last)
			}
			line := fmt.Sprintf("%s %s %s%s%s%s%s%s", box, cell(sBold.Render(d.in.Name), 20),
				cell(free, 12), cell(size, 12), cell(name, 20), cell(sets, 32), cell(last, 14), status)
			if i == w.cursor {
				line = sSelected.Render(cell(line, width-4))
			}
			b.WriteString("  " + line + "\n")
		}
		if w.inTab {
			b.WriteString("\n " + help("↑↓", "move", "space", "back up to it", "m", "it holds backups", "enter", "register"))
		} else {
			b.WriteString("\n " + help("↑↓", "move", "space", "back up to it", "m", "it holds backups", "enter", "register", "esc", "close"))
		}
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
			b.WriteString("\n  " + sDim.Render("Backup media: bak remembers this disk and never backs it up or suggests it.") + "\n")
		} else {
			row(fName, "backup volume", f.name.View())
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
		if w.inTab {
			b.WriteString("\n " + help("any key", "continue"))
		} else {
			b.WriteString("\n " + help("any key", "close"))
		}
	}
	if w.err != "" {
		b.WriteString("\n\n " + sFail.Render(w.err))
	}
	return b.String()
}

// RunVolumeWizard runs the wizard on its own (bak volume detect).
func RunVolumeWizard(ctx context.Context) error {
	m := &wizardApp{w: newVolWizard()}
	p := tea.NewProgram(m, tea.WithContext(ctx))
	_, err := p.Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	if m.w.step == stepDone {
		fmt.Println(sOK.Render("✓ Saved"))
		for _, r := range m.w.result {
			fmt.Println("  " + r)
		}
		for _, n := range m.w.next {
			fmt.Println("  next: " + n)
		}
	}
	return err
}

type wizardApp struct {
	w     *volWizard
	width int
}

func (a *wizardApp) Init() tea.Cmd { return a.w.init() }

func (a *wizardApp) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return a, tea.Quit
		}
	}
	c := a.w.update(msg)
	if a.w.closed || a.w.step == stepDone {
		return a, tea.Quit
	}
	return a, c
}

func (a *wizardApp) View() string {
	if a.w.step == stepDone {
		return ""
	}
	return "\n " + strings.ReplaceAll(a.w.view(max(a.width, 80)), "\n", "\n ") + "\n"
}
