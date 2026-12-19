package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/dustin/go-humanize"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/repository"
	"github.com/helloguille/backup-code/internal/restorer"
	"github.com/helloguille/backup-code/internal/sys"
)

// The snapshot browser: walk the folders of one snapshot like a file
// browser, each entry marked against the previous snapshot of the same set
// (+ new, ~ changed, − removed), and restore any file or folder.
type snapBrowser struct {
	mu       sync.Mutex // repo and closed: the opening runs in the background
	closed   bool
	storage  string
	sn, prev *bak.Snapshot
	repo     *repository.Repository
	stack    []*browseDir
	onlyChg  bool
	loading  bool
	err      error
	restore  *restoreMenu
	focus    bool                // the arrows are in here (not in the snapshot list)
	atHead   bool                // the title line is selected: the whole snapshot
	sizes    map[string][2]int64 // folder path → bytes, files (counted in the background)
}

type folderSizeMsg struct {
	b            *snapBrowser
	path         string
	bytes, files int64
}

// errClosed: the browser was closed while something still read from it.
var errClosed = errors.New("the snapshot was closed")

// loadTree reads a tree from the browser's repository. Background work
// outlives the browser (the selection moves on and closes it): then it
// gets errClosed, never a repository that is gone.
func (b *snapBrowser) loadTree(ctx context.Context, id bak.ID) (*bak.Tree, error) {
	b.mu.Lock()
	repo := b.repo
	b.mu.Unlock()
	if repo == nil {
		return nil, errClosed
	}
	return repo.LoadTree(ctx, id)
}

// sizeFolders counts the folders of d, one after another, in the background.
func (b *snapBrowser) sizeFolders(ctx context.Context, d *browseDir) tea.Cmd {
	if d == nil {
		return nil
	}
	var todo []string
	var trees []bak.ID
	for _, e := range d.entries {
		p := path.Join(d.path, e.node.Name)
		if _, ok := b.sizes[p]; ok || e.node.Type != bak.NodeDir || e.node.Subtree == nil || e.fromPrev {
			continue
		}
		todo, trees = append(todo, p), append(trees, *e.node.Subtree)
	}
	var cmds []tea.Cmd
	for i := range todo {
		p, id := todo[i], trees[i]
		cmds = append(cmds, func() tea.Msg {
			var bytes, files int64
			var walk func(id bak.ID)
			walk = func(id bak.ID) {
				t, err := b.loadTree(ctx, id)
				if err != nil || ctx.Err() != nil {
					return
				}
				for _, n := range t.Nodes {
					switch {
					case n.Type == bak.NodeDir && n.Subtree != nil:
						walk(*n.Subtree)
					case n.Type == bak.NodeFile:
						bytes += int64(n.Size)
						files++
					}
				}
			}
			walk(id)
			return folderSizeMsg{b: b, path: p, bytes: bytes, files: files}
		})
	}
	return tea.Sequence(cmds...)
}

type browseDir struct {
	path    string // inside the snapshot, slash form: /Users/me/code
	entries []browseEntry
	cursor  int
}

type browseEntry struct {
	node     *bak.Node
	change   rune // 0 same, '+' new, '~' changed, '-' removed (only in prev)
	fromPrev bool
}

type browseDirMsg struct {
	b    *snapBrowser // the browser it is for: an older one's answers are dropped
	dirs []*browseDir // opened folders, outermost first
	err  error
}

type restoreMenu struct {
	whole   bool // the whole snapshot, not one file or folder
	entry   browseEntry
	path    string // snapshot path of the entry
	cursor  int    // index in options()
	newDir  string
	running bool
	plan    *restorePlan // what restoring in place would do; nil while checking
}

// restorePlan compares the snapshot's files with what is on disk now.
type restorePlan struct {
	newFiles, same int
	replace        []string // local files that differ and would be replaced
	err            error
}

type restorePlanMsg struct {
	menu *restoreMenu
	plan *restorePlan
}

// planRestore walks the entry's files in the snapshot and checks each one
// against the file at its original place.
func (b *snapBrowser) planRestore(ctx context.Context, r *restoreMenu) tea.Cmd {
	repo, p, node := b.repo, r.path, r.entry.node
	return func() tea.Msg {
		plan := &restorePlan{}
		var walk func(n *bak.Node, snapPath string)
		walk = func(n *bak.Node, snapPath string) {
			if ctx.Err() != nil {
				return
			}
			local := bak.LocalPath(snapPath)
			fi, err := os.Lstat(local)
			if n.Type == bak.NodeDir {
				if err == nil && !fi.IsDir() {
					plan.replace = append(plan.replace, local) // a file where the folder goes
				}
				if n.Subtree == nil {
					return
				}
				t, err := repo.LoadTree(ctx, *n.Subtree)
				if err != nil {
					plan.err = err
					return
				}
				for _, c := range t.Nodes {
					walk(c, path.Join(snapPath, c.Name))
				}
				return
			}
			switch {
			case err != nil:
				plan.newFiles++
			case fi.Mode().IsRegular() && n.Type == bak.NodeFile && fi.Size() == int64(n.Size) && fi.ModTime().Equal(n.ModTime):
				plan.same++
			default:
				plan.replace = append(plan.replace, local)
			}
		}
		walk(node, p)
		return restorePlanMsg{menu: r, plan: plan}
	}
}

type restoreDoneMsg struct {
	text string
	err  error
}

// openBrowser starts browsing sn; it opens the storage once for the session.
func openBrowser(m *model, storage string, sn *bak.Snapshot, list bak.Snapshots) (*snapBrowser, tea.Cmd) {
	b := &snapBrowser{storage: storage, sn: sn, loading: true}
	for _, o := range list.OfSet(sn.Set) {
		if o.Time.Before(sn.Time) && o.Open == sn.Open { // compared within one repository
			b.prev = o
			break
		}
	}
	c, ctx := m.cfg, m.ctx
	return b, func() tea.Msg {
		repo, err := ops.OpenSnapshot(ctx, c, storage, sn)
		if err != nil {
			return browseDirMsg{b: b, err: err}
		}
		b.mu.Lock()
		if b.closed { // the selection moved on while it opened
			b.mu.Unlock()
			repo.Close()
			return nil
		}
		b.repo = repo
		b.mu.Unlock()
		// Start where the set's folders are: skip single-folder chains
		// (/ → Users → me) down to the first folder with a choice.
		p := "/"
		var chain []*browseDir // kept, so ← can still go up
		for {
			d, err := b.load(ctx, p)
			if err != nil {
				return browseDirMsg{b: b, err: err}
			}
			chain = append(chain, d)
			if len(d.entries) != 1 || d.entries[0].node.Type != bak.NodeDir {
				return browseDirMsg{b: b, dirs: chain}
			}
			p = path.Join(p, d.entries[0].node.Name)
		}
	}
}

func (b *snapBrowser) close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	if b.repo != nil {
		b.repo.Close()
		b.repo = nil
	}
}

// treeAt follows a slash path down a snapshot's trees.
func (b *snapBrowser) treeAt(ctx context.Context, sn *bak.Snapshot, p string) (*bak.Tree, error) {
	t, err := b.loadTree(ctx, sn.Tree)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.Trim(p, "/"), "/") {
		if part == "" {
			continue
		}
		n := t.Find(part)
		if n == nil || n.Subtree == nil {
			return nil, os.ErrNotExist
		}
		if t, err = b.loadTree(ctx, *n.Subtree); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// load lists one folder, marking each entry against the previous snapshot.
func (b *snapBrowser) load(ctx context.Context, p string) (*browseDir, error) {
	cur, err := b.treeAt(ctx, b.sn, p)
	if err != nil {
		return nil, err
	}
	var old *bak.Tree
	if b.prev != nil {
		old, _ = b.treeAt(ctx, b.prev, p) // missing: the whole folder is new
	}
	d := &browseDir{path: p}
	seen := map[string]bool{}
	for _, n := range cur.Nodes {
		e := browseEntry{node: n}
		seen[n.Name] = true
		switch {
		case b.prev == nil:
		case old == nil:
			e.change = '+'
		default:
			o := old.Find(n.Name)
			switch {
			case o == nil:
				e.change = '+'
			case n.Type != o.Type:
				e.change = '~'
			case n.Type == bak.NodeDir:
				if n.Subtree == nil || o.Subtree == nil || *n.Subtree != *o.Subtree {
					e.change = '~'
				}
			case !sameNode(n, o):
				e.change = '~'
			}
		}
		d.entries = append(d.entries, e)
	}
	if old != nil {
		for _, o := range old.Nodes {
			if !seen[o.Name] {
				d.entries = append(d.entries, browseEntry{node: o, change: '-', fromPrev: true})
			}
		}
	}
	sort.SliceStable(d.entries, func(i, j int) bool { // folders first, then by name
		a, c := d.entries[i].node, d.entries[j].node
		if (a.Type == bak.NodeDir) != (c.Type == bak.NodeDir) {
			return a.Type == bak.NodeDir
		}
		return strings.ToLower(a.Name) < strings.ToLower(c.Name)
	})
	return d, nil
}

func sameNode(a, b *bak.Node) bool {
	if a.Size != b.Size || len(a.Content) != len(b.Content) || a.LinkTarget != b.LinkTarget {
		return false
	}
	for i := range a.Content {
		if a.Content[i] != b.Content[i] {
			return false
		}
	}
	return true
}

func (b *snapBrowser) dir() *browseDir {
	if len(b.stack) == 0 {
		return nil
	}
	return b.stack[len(b.stack)-1]
}

// visible is the current folder's entries, only changed ones with c.
func (b *snapBrowser) visible() []browseEntry {
	d := b.dir()
	if d == nil {
		return nil
	}
	if !b.onlyChg {
		return d.entries
	}
	var out []browseEntry
	for _, e := range d.entries {
		if e.change != 0 {
			out = append(out, e)
		}
	}
	return out
}

// update handles a key; done is true when the browser should close.
func (b *snapBrowser) update(m *model, k string) (tea.Cmd, bool) {
	if b.restore != nil {
		return b.restoreKey(m, k), false
	}
	if b.loading {
		if k == "esc" {
			return nil, true
		}
		return nil, false
	}
	if k == "o" && b.sn.Open {
		return b.openLatest(m), false
	}
	d := b.dir()
	if d == nil || b.repo == nil { // it did not open: only the way back
		switch k {
		case "esc", "left", "h", "backspace":
			return nil, true
		}
		return nil, false
	}
	vis := b.visible()
	if b.atHead { // the whole snapshot is selected
		switch k {
		case "esc", "left", "h", "backspace":
			return nil, true
		case "down", "j":
			b.atHead = false
		case "R":
			return b.restoreWhole(m), false
		}
		return nil, false
	}
	switch k {
	case "esc", "left", "h", "backspace":
		if len(b.stack) <= 1 {
			return nil, true // back to the snapshot list
		}
		b.stack = b.stack[:len(b.stack)-1]
	case "up", "k":
		if d.cursor == 0 {
			b.atHead = true // up to the snapshot itself
		}
		d.cursor = max(d.cursor-1, 0)
	case "down", "j":
		d.cursor = min(d.cursor+1, max(len(vis)-1, 0))
	case "c":
		b.onlyChg = !b.onlyChg
		d.cursor = 0
	case "enter", "right", "l":
		if d.cursor >= len(vis) {
			return nil, false
		}
		e := vis[d.cursor]
		if e.node.Type != bak.NodeDir || e.fromPrev {
			return nil, false
		}
		b.loading = true
		p, ctx := path.Join(d.path, e.node.Name), m.ctx
		return func() tea.Msg {
			nd, err := b.load(ctx, p)
			if err != nil {
				return browseDirMsg{b: b, err: err}
			}
			return browseDirMsg{b: b, dirs: []*browseDir{nd}}
		}, false
	case "R":
		if d.cursor < len(vis) {
			e := vis[d.cursor]
			home, _ := os.UserHomeDir()
			dl := filepath.Join(home, "Downloads")
			if _, err := os.Stat(dl); err != nil {
				dl = home
			}
			b.restore = &restoreMenu{entry: e, path: path.Join(d.path, e.node.Name),
				newDir: filepath.Join(dl, fmt.Sprintf(cfg.Name+"-restore-%s-%s", b.sn.Set, b.snOf(e).Time.Local().Format("20060102-1504")))}
			return b.planRestore(m.ctx, b.restore), false
		}
	}
	return nil, false
}

// restoreWhole opens the restore menu for everything in the snapshot.
func (b *snapBrowser) restoreWhole(m *model) tea.Cmd {
	home, _ := os.UserHomeDir()
	dl := filepath.Join(home, "Downloads")
	if _, err := os.Stat(dl); err != nil {
		dl = home
	}
	tree := b.sn.Tree
	b.restore = &restoreMenu{whole: true, path: "/",
		entry:  browseEntry{node: &bak.Node{Type: bak.NodeDir, Subtree: &tree}},
		newDir: filepath.Join(dl, fmt.Sprintf(cfg.Name+"-restore-%s-%s", b.sn.Set, b.sn.Time.Local().Format("20060102-1504")))}
	return b.planRestore(m.ctx, b.restore)
}

// snapPaths names what a snapshot holds: its include paths.
func snapPaths(sn *bak.Snapshot) string {
	var ps []string
	for _, p := range sn.Paths {
		ps = append(ps, tilde(bak.LocalPath(p)))
	}
	return strings.Join(ps, ", ")
}

// snOf is the snapshot an entry comes from (removed ones: the previous).
func (b *snapBrowser) snOf(e browseEntry) *bak.Snapshot {
	if e.fromPrev {
		return b.prev
	}
	return b.sn
}

func (b *snapBrowser) restoreKey(m *model, k string) tea.Cmd {
	r := b.restore
	if r.running {
		return nil
	}
	opts := r.options()
	switch k {
	case "esc":
		b.restore = nil
	case "up", "k":
		r.cursor = max(r.cursor-1, 0)
	case "down", "j":
		r.cursor = min(r.cursor+1, len(opts)-1)
	case "enter":
		target := r.newDir
		if opts[r.cursor] == "original" {
			if r.plan == nil || r.plan.err != nil {
				return nil // still checking what would be replaced
			}
			target = "/"
		}
		r.running = true
		plan := r.plan
		sn, repo, ctx, p := b.snOf(r.entry), b.repo, m.ctx, r.path
		return func() tea.Msg {
			var st restorer.Stats
			kept := 0
			stamp := ".before-restore-" + time.Now().Format("20060102-1504")
			if target == "/" {
				if len(plan.replace) == 0 && plan.newFiles == 0 {
					what := tilde(bak.LocalPath(p))
					if r.whole {
						what = snapPaths(sn)
					}
					return restoreDoneMsg{text: what + " is already the same as in the snapshot; nothing changed"}
				}
				// Keep every current version that would be replaced.
				for _, f := range plan.replace {
					if err := os.Rename(f, f+stamp); err != nil {
						return restoreDoneMsg{err: fmt.Errorf("could not keep %s, nothing restored: %w", tilde(f), err)}
					}
					kept++
				}
			}
			if err := restorer.Restore(ctx, repo, sn, target, p, &st); err != nil {
				if kept > 0 { // say where the current versions went
					err = fmt.Errorf("%w; %d current files were kept, renamed with %s at the end", err, kept, stamp)
				}
				return restoreDoneMsg{err: err}
			}
			where := bak.LocalPath(p)
			if r.whole { // full paths, in place or under the new folder
				text := fmt.Sprintf("restored the %s snapshot (%s files, %s)", sn.Set, humanize.Comma(st.Files.Load()), ops.HumanBytes(st.Bytes.Load()))
				if target != "/" {
					text += " to " + tilde(target)
				} else if kept > 0 {
					text += " | " + plural(kept, "previous version", "previous versions") + " kept as <name>" + stamp
				}
				return restoreDoneMsg{text: text}
			}
			if target == "/" {
				text := fmt.Sprintf("restored %s (%s)", tilde(where), ops.HumanBytes(st.Bytes.Load()))
				if n := st.Files.Load(); n != 1 {
					text = fmt.Sprintf("restored %s (%s files, %s)", tilde(where), humanize.Comma(n), ops.HumanBytes(st.Bytes.Load()))
				}
				switch {
				case kept == 1:
					text += " | previous version kept as " + filepath.Base(plan.replace[0]) + stamp
				case kept > 1:
					text += " | " + plural(kept, "", "previous versions") + " kept as <name>" + stamp
				}
				return restoreDoneMsg{text: text}
			}
			if target != "/" {
				// The restorer keeps full paths (target/Users/me/…); lift the
				// item to the top of the new folder and drop the empty chain.
				full := filepath.Join(target, filepath.FromSlash(p))
				where = filepath.Join(target, path.Base(p))
				for i := 2; ; i++ {
					if _, err := os.Lstat(where); os.IsNotExist(err) {
						break
					}
					where = filepath.Join(target, fmt.Sprintf("%s (%d)", path.Base(p), i))
				}
				if err := os.Rename(full, where); err != nil {
					where = full
				} else {
					first := strings.SplitN(strings.TrimPrefix(filepath.ToSlash(filepath.FromSlash(p)), "/"), "/", 2)[0]
					_ = os.RemoveAll(filepath.Join(target, first))
				}
			}
			return restoreDoneMsg{text: fmt.Sprintf("restored %s (%s) to %s",
				plural(int(st.Files.Load()), "file", "files"), ops.HumanBytes(st.Bytes.Load()), tilde(where))}
		}
	}
	return nil
}

// view draws the browser w columns wide; help gives its key line.
func (b *snapBrowser) view(m *model, w int) string {
	var lines []string
	// One line: set, date, and the snapshot's size.
	info := Ago(time.Now(), b.sn.Time)
	if s := b.sn.Summary; s != nil {
		info += fmt.Sprintf(" | %s files | %s", humanize.Comma(s.TotalFiles), ops.HumanBytes(s.TotalBytes))
	}
	if b.prev != nil { // what the change marks compare with
		info += " | vs " + b.prev.Time.Local().Format("01-02 15:04")
	}
	if b.sn.Open {
		info += " | unencrypted"
	}
	info += " | " + b.sn.ID().Str()
	head := sKey.Render(b.sn.Set) + "  " + b.sn.Time.Local().Format("2006-01-02 15:04") + sDim.Render("  "+info)
	lines = append(lines, head)
	d := b.dir()
	switch {
	case b.err != nil:
		lines = append(lines, "", sFail.Render(b.err.Error()))
	case d == nil:
		lines = append(lines, "", m.spin.View()+sDim.Render(" opening the snapshot…"))
	default:
		where := tilde(bak.LocalPath(d.path))
		if b.loading {
			where += "  " + m.spin.View()
		}
		filter := ""
		if b.onlyChg {
			filter = sWarn.Render("  only changes")
		}
		lines = append(lines, sAccent.Render(where)+filter, "")

		vis := b.visible()
		var counts [3]int
		for _, e := range d.entries {
			switch e.change {
			case '+':
				counts[0]++
			case '~':
				counts[1]++
			case '-':
				counts[2]++
			}
		}
		height := m.bodyHeight() - 10 // minus the ". (full)" row
		start := 0
		if d.cursor >= height {
			start = d.cursor - height + 1
		}
		nameW := min(max(w-46, 16), 70) // keep the columns near the names
		lines = append(lines, sHeader.Render("    "+cell("NAME", nameW)+cell("SIZE", 12)+cell("FILES", 10)+cell("MODIFIED", 18)))
		// First row: ". (full)", the whole snapshot, to restore all of it.
		{
			size, files := "", ""
			if sm := b.sn.Summary; sm != nil {
				size, files = ops.HumanBytes(sm.TotalBytes), humanize.Comma(sm.TotalFiles)
			}
			when := b.sn.Time.Local().Format("2006-01-02 15:04")
			if b.focus && b.atHead {
				lines = append(lines, sAccent.Render("▌ ")+"  "+selRow.Render(cell(". (full)", nameW)+cell(size, 12)+cell(files, 10)+when))
			} else {
				lines = append(lines, "    "+sCode.Render(".")+sDim.Render(cell(" (full)", nameW-1))+cell(size, 12)+cell(files, 10)+sDim.Render(when))
			}
		}
		if len(vis) == 0 {
			lines = append(lines, sDim.Render("    nothing here"))
		}
		for i := start; i < len(vis) && i < start+height; i++ {
			e := vis[i]
			mark := "  "
			switch e.change {
			case '+':
				mark = sOK.Render("+ ")
			case '~':
				mark = sWarn.Render("~ ")
			case '-':
				mark = sFail.Render("− ")
			}
			name, size, files := e.node.Name, ops.HumanBytes(int64(e.node.Size)), ""
			style := sText
			switch e.node.Type {
			case bak.NodeDir:
				name, size, files, style = name+"/", sDim.Render("…"), sDim.Render("…"), sCode
				if sz, ok := b.sizes[path.Join(d.path, e.node.Name)]; ok {
					size, files = ops.HumanBytes(sz[0]), humanize.Comma(sz[1])
				}
			case bak.NodeSymlink:
				name += " → " + e.node.LinkTarget
			}
			if e.fromPrev {
				style = sDim
				name += sDim.Render("  (removed; restorable from the previous snapshot)")
			}
			pointer := "  "
			row := style.Render(cell(name, nameW)) + cell(size, 12) + cell(files, 10) + sDim.Render(e.node.ModTime.Local().Format("2006-01-02 15:04"))
			if i == d.cursor && b.focus && !b.atHead { // highlighted like the selected set
				pointer = sAccent.Render("▌ ")
				row = selRow.Render(ansi.Strip(cell(name, nameW)+cell(size, 12)+cell(files, 10)) + e.node.ModTime.Local().Format("2006-01-02 15:04"))
			}
			lines = append(lines, pointer+mark+row)
		}
		if b.prev != nil {
			lines = append(lines, "", sDim.Render("in this folder: ")+sOK.Render(fmt.Sprintf("%d new", counts[0]))+sDim.Render(" | ")+
				sWarn.Render(fmt.Sprintf("%d changed", counts[1]))+sDim.Render(" | ")+sFail.Render(fmt.Sprintf("%d removed", counts[2])))
		}
	}
	body := strings.Join(lines, "\n")
	if r := b.restore; r != nil {
		body += "\n\n" + r.view(b, w)
	}
	return body
}

func (b *snapBrowser) help() string {
	if b.restore != nil {
		return help("↑↓", "choose", "enter", "restore", "esc", "cancel")
	}
	chg := "only changes"
	if b.onlyChg {
		chg = "show all"
	}
	var open []string
	if b.sn.Open {
		open = []string{"o", "readable copy (latest)"}
	}
	if b.atHead {
		return help(append([]string{"↑↓", "select", "R", "restore the whole snapshot", "esc", "to the list"}, open...)...)
	}
	return help(append([]string{"↑↓", "select", "enter/→", "open folder", "←", "up", "esc", "to the list", "c", chg, "R", "restore"}, open...)...)
}

// openLatest shows the set's readable copy (its latest snapshot as plain
// files) in the file manager.
func (b *snapBrowser) openLatest(m *model) tea.Cmd {
	dir, err := ops.LatestDir(m.cfg, b.storage, b.sn.Set)
	switch {
	case err != nil:
		m.flash = sFail.Render("✗ " + err.Error())
	case dir == "":
		m.flash = "this storage keeps no readable copy (only disks and folders do)"
	default:
		if _, err := os.Stat(dir); err != nil {
			m.flash = "no readable copy yet: it is made by the next backup"
		} else if err := sys.OpenFolder(dir); err != nil {
			m.flash = sFail.Render("✗ " + err.Error())
		} else {
			m.flash = "opened " + tilde(dir)
		}
	}
	return nil
}

func (r *restoreMenu) view(b *snapBrowser, w int) string {
	what := tilde(bak.LocalPath(r.path))
	if r.entry.node.Type == bak.NodeDir {
		what += "/"
	}
	title := "Restore " + what
	if r.whole {
		what = snapPaths(b.sn)
		title = "Restore the whole snapshot: " + what
	}
	body := sBold.Render(title) + sDim.Render("  from "+b.snOf(r.entry).Time.Local().Format("2006-01-02 15:04")) + "\n\n"
	if r.running {
		return sApprove.Width(w).Render(body + "restoring…")
	}
	row := func(i int, text, note string) string {
		if i == r.cursor {
			return sAccent.Render(fmt.Sprintf("› %d. ", i+1)) + sAccent.Bold(true).Render(text) + sDim.Render(note)
		}
		return fmt.Sprintf("  %d. ", i+1) + text + sDim.Render(note)
	}
	for i, o := range r.options() {
		if i > 0 {
			body += "\n"
		}
		if o == "newdir" {
			body += row(i, "New folder: "+tilde(r.newDir), "")
			continue
		}
		note, warn := r.planText()
		body += row(i, "Original: "+what, "  ("+note+")") + warn
	}
	return sApprove.Width(w).Render(body)
}

// got files a loaded folder (or the first chain of folders).
func (b *snapBrowser) got(m *model, msg browseDirMsg) tea.Cmd {
	b.loading = false
	if msg.err != nil {
		b.err = msg.err
		return nil
	}
	b.err = nil
	b.stack = append(b.stack, msg.dirs...)
	if b.sizes == nil {
		b.sizes = map[string][2]int64{}
	}
	return b.sizeFolders(m.ctx, b.dir())
}

// options lists where a restore can go, the item's own place first. On
// Windows a snapshot path is not a Windows path, so only a new folder.
func (r *restoreMenu) options() []string {
	if runtime.GOOS == "windows" {
		return []string{"newdir"}
	}
	return []string{"original", "newdir"}
}

// planText sums up restoring in place in a few words, plus warning lines
// naming the files that would be replaced (each one is kept, renamed).
func (r *restoreMenu) planText() (string, string) {
	p := r.plan
	switch {
	case p == nil:
		return "checking…", ""
	case p.err != nil:
		return "cannot check: " + p.err.Error(), ""
	case len(p.replace) == 0 && p.newFiles == 0:
		return "same, nothing to restore", ""
	}
	var parts []string
	if p.newFiles > 0 {
		parts = append(parts, plural(p.newFiles, "file missing", "files missing"))
	}
	if p.same > 0 {
		parts = append(parts, plural(p.same, "file the same", "files the same"))
	}
	n := len(p.replace)
	if n == 0 {
		return strings.Join(append(parts, "nothing overwritten"), ", "), ""
	}
	if r.entry.node.Type != bak.NodeDir { // one file: say it in the note
		return "differs: replaced, the current one kept as " + r.entry.node.Name + ".before-restore-…", ""
	}
	parts = append(parts, plural(n, "file differs", "files differ"))
	ind := "\n       "
	warn := ind + sWarn.Render("⚠ replaced, the current version kept as <name>.before-restore-…:")
	for _, f := range p.replace[:min(n, 3)] {
		warn += ind + "  " + sWarn.Render(tilde(f))
	}
	if n > 3 {
		warn += ind + sDim.Render(fmt.Sprintf("  + %d more", n-3))
	}
	return strings.Join(parts, ", "), warn
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return humanize.Comma(int64(n)) + " " + many
}
