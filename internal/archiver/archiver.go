package archiver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/restic/chunker"
	"golang.org/x/sync/errgroup"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/filter"
	"github.com/helloguille/backup-code/internal/repository"
)

// Progress is updated while a backup runs; read it from any goroutine.
type Progress struct {
	Files, Dirs, Bytes, BytesRead, Excluded atomic.Int64
	current                                 atomic.Value
}

func (p *Progress) Current() string {
	s, _ := p.current.Load().(string)
	return s
}

// Options configure one backup.
type Options struct {
	Storage  string        // policies may include or exclude folders per storage
	Rules    *filter.Rules // global + set excludes
	Parent   *bak.Snapshot // previous snapshot of the set, for change detection
	Workers  int           // files read in parallel per folder (default 4)
	Progress *Progress
}

// Archiver writes folders into a repository.
type Archiver struct {
	repo *repository.Repository
	opt  Options
	pool sync.Pool

	mu   sync.Mutex
	sum  bak.SnapshotSummary
	warn []string
}

func New(repo *repository.Repository, opt Options) *Archiver {
	if opt.Workers <= 0 {
		opt.Workers = 4
	}
	if opt.Progress == nil {
		opt.Progress = &Progress{}
	}
	a := &Archiver{repo: repo, opt: opt}
	a.pool.New = func() any { b := make([]byte, chunker.MaxSize); return &b }
	return a
}

// Snapshot backs up paths (absolute) and returns the root tree and a summary.
// The tree mirrors the full paths, like restic: /Users/me/code/shop is
// stored as Users → me → code → shop.
func (a *Archiver) Snapshot(ctx context.Context, paths []string) (bak.ID, *bak.SnapshotSummary, error) {
	a.sum = bak.SnapshotSummary{Start: time.Now()}
	root := &vdir{children: map[string]*vdir{}}
	var parentRoot *bak.Tree
	if a.opt.Parent != nil {
		if t, err := a.repo.LoadTree(ctx, a.opt.Parent.Tree); err == nil {
			parentRoot = t
		} else {
			a.warnf("parent snapshot unreadable, reading every file: %v", err)
		}
	}
	a.sum.Paths = map[string]bak.PathStat{}
	for _, p := range paths {
		a.mu.Lock()
		files0, bytes0 := a.sum.TotalFiles, a.sum.TotalBytes
		a.mu.Unlock()
		node, err := a.saveRoot(ctx, p, parentRoot)
		a.addSum(func(s *bak.SnapshotSummary) { // saveRoot waits for its files
			s.Paths[p] = bak.PathStat{Files: s.TotalFiles - files0, Bytes: s.TotalBytes - bytes0}
		})
		if err != nil {
			return bak.ID{}, nil, err
		}
		if node != nil {
			root.insert(p, node)
		}
	}
	id, err := a.saveVirtual(ctx, "/", root)
	if root.node != nil && root.node.Subtree != nil { // "/" itself is an include: its tree is the snapshot's
		id, err = *root.node.Subtree, nil
	}
	if err != nil {
		return bak.ID{}, nil, err
	}
	if err := a.repo.Flush(ctx); err != nil {
		return bak.ID{}, nil, err
	}
	a.sum.End = time.Now()
	a.sum.BlobsAdded = a.repo.BlobsAdded.Load()
	a.sum.BytesAdded = a.repo.BytesAdded.Load()
	a.sum.Excluded = a.opt.Progress.Excluded.Load()
	a.sum.Warnings = a.warn
	return id, &a.sum, nil
}

// saveRoot archives one include path; nil means it was excluded by its policy.
func (a *Archiver) saveRoot(ctx context.Context, path string, parentRoot *bak.Tree) (*bak.Node, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("include %s: %w", path, err)
	}
	old := findPath(ctx, a.repo, parentRoot, path)
	if !info.IsDir() {
		return a.saveFileNode(ctx, path, info, old)
	}
	rules, ok, why, err := EnterDir(path, a.opt.Rules, a.opt.Storage)
	if err != nil {
		return nil, err
	}
	if !ok {
		a.warnf("%s left out (%s, by its .backup.json)", path, why)
		return nil, nil
	}
	return a.saveDirNode(ctx, path, info, rules, old)
}

func (a *Archiver) saveDirNode(ctx context.Context, path string, info fs.FileInfo, rules *filter.Rules, old *bak.Node) (*bak.Node, error) {
	var parent *bak.Tree
	if old != nil && old.Type == bak.NodeDir && old.Subtree != nil {
		parent, _ = a.repo.LoadTree(ctx, *old.Subtree)
	}
	id, err := a.saveDir(ctx, path, rules, parent)
	if err != nil {
		return nil, err
	}
	n := nodeFromInfo(filepath.Base(path), info)
	n.Subtree = &id
	return n, nil
}

// saveDir stores one folder and returns its tree ID.
func (a *Archiver) saveDir(ctx context.Context, dir string, rules *filter.Rules, parent *bak.Tree) (bak.ID, error) {
	if err := ctx.Err(); err != nil {
		return bak.ID{}, err
	}
	a.opt.Progress.Dirs.Add(1)
	a.addSum(func(s *bak.SnapshotSummary) { s.Dirs++ })
	entries, excluded, warnings, err := Select(dir, rules, a.opt.Storage)
	if err != nil {
		a.warnf("%v", err)
		return a.repo.SaveTree(ctx, &bak.Tree{})
	}
	a.opt.Progress.Excluded.Add(int64(len(excluded)))
	for _, w := range warnings {
		a.warnf("%s", w)
	}

	tree := &bak.Tree{}
	var mu sync.Mutex
	add := func(n *bak.Node) { mu.Lock(); tree.Nodes = append(tree.Nodes, n); mu.Unlock() }

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(a.opt.Workers)
	for _, e := range entries {
		if e.Info.IsDir() {
			continue
		}
		g.Go(func() error {
			n, err := a.saveFileNode(gctx, e.Path, e.Info, parent.Find(e.Info.Name()))
			if err != nil {
				return err
			}
			if n != nil {
				add(n)
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return bak.ID{}, err
	}
	for _, e := range entries {
		if !e.Info.IsDir() {
			continue
		}
		n, err := a.saveDirNode(ctx, e.Path, e.Info, e.Rules, parent.Find(e.Info.Name()))
		if err != nil {
			return bak.ID{}, err
		}
		add(n)
	}
	return a.repo.SaveTree(ctx, tree)
}

// saveFileNode stores a file or symlink. Unreadable files become warnings (nil node).
func (a *Archiver) saveFileNode(ctx context.Context, path string, info fs.FileInfo, old *bak.Node) (*bak.Node, error) {
	n := nodeFromInfo(info.Name(), info)
	if n.Type == bak.NodeSymlink {
		t, err := os.Readlink(path)
		if err != nil {
			a.warnf("%v", err)
			return nil, nil
		}
		n.LinkTarget = t
		return n, nil
	}
	a.opt.Progress.current.Store(path)
	a.opt.Progress.Files.Add(1)
	a.opt.Progress.Bytes.Add(int64(n.Size))
	a.addSum(func(s *bak.SnapshotSummary) { s.TotalFiles++; s.TotalBytes += int64(n.Size) })

	if n.SameFile(old) && a.allStored(old.Content) {
		n.Content = old.Content
		a.addSum(func(s *bak.SnapshotSummary) { s.FilesUnchanged++ })
		return n, nil
	}
	content, size, err := a.saveContent(ctx, path)
	if err != nil {
		if ctx.Err() != nil || isRepoErr(err) {
			return nil, err
		}
		a.warnf("%v", err)
		return nil, nil
	}
	n.Content, n.Size = content, size
	a.addSum(func(s *bak.SnapshotSummary) {
		if old == nil {
			s.FilesNew++
		} else {
			s.FilesChanged++
		}
	})
	return n, nil
}

type repoErr struct{ error }

func (e repoErr) Unwrap() error { return e.error }

func isRepoErr(err error) bool { var r repoErr; return errors.As(err, &r) }

// saveContent splits a file into content-defined chunks and stores each one.
// Unchanged regions of an edited file produce the same chunks, so only the
// changed parts are uploaded.
func (a *Archiver) saveContent(ctx context.Context, path string) ([]bak.ID, uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	bufp := a.pool.Get().(*[]byte)
	defer a.pool.Put(bufp)

	ch := chunker.New(f, a.repo.Config().ChunkerPolynomial)
	var ids []bak.ID
	var size uint64
	for {
		c, err := ch.Next(*bufp)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("reading %s: %w", path, err)
		}
		id, _, err := a.repo.SaveBlob(ctx, bak.DataBlob, c.Data)
		if err != nil {
			return nil, 0, repoErr{err}
		}
		ids = append(ids, id)
		size += uint64(c.Length)
		a.opt.Progress.BytesRead.Add(int64(c.Length))
	}
	a.addSum(func(s *bak.SnapshotSummary) { s.BytesRead += int64(size) })
	return ids, size, nil
}

func (a *Archiver) allStored(ids []bak.ID) bool {
	for _, id := range ids {
		if !a.repo.Index().Has(bak.BlobHandle{ID: id, Type: bak.DataBlob}) {
			return false
		}
	}
	return true
}

func (a *Archiver) addSum(f func(*bak.SnapshotSummary)) {
	a.mu.Lock()
	f(&a.sum)
	a.mu.Unlock()
}

func (a *Archiver) warnf(format string, args ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.warn) < 200 {
		a.warn = append(a.warn, fmt.Sprintf(format, args...))
	} else if len(a.warn) == 200 {
		a.warn = append(a.warn, "… more warnings not shown")
	}
}

func nodeFromInfo(name string, fi fs.FileInfo) *bak.Node {
	n := &bak.Node{Name: name, Mode: uint32(fi.Mode()), ModTime: fi.ModTime().UTC()}
	switch {
	case fi.IsDir():
		n.Type = bak.NodeDir
	case fi.Mode()&fs.ModeSymlink != 0:
		n.Type = bak.NodeSymlink
	default:
		n.Type = bak.NodeFile
		n.Size = uint64(fi.Size())
	}
	n.Inode = inode(fi)
	return n
}

// ---- the virtual tree joining include paths at their common ancestors ----

type vdir struct {
	children map[string]*vdir
	node     *bak.Node // set for an include path itself
}

func (v *vdir) insert(path string, n *bak.Node) {
	parts := strings.FieldsFunc(bak.SnapshotPath(path), func(r rune) bool { return r == '/' })
	if len(parts) > 0 {
		// the name it has in the snapshot: a drive's root (D:\) is the folder D
		n.Name = parts[len(parts)-1]
	}
	cur := v
	for _, p := range parts {
		next := cur.children[p]
		if next == nil {
			next = &vdir{children: map[string]*vdir{}}
			cur.children[p] = next
		}
		cur = next
	}
	cur.node = n
}

func (a *Archiver) saveVirtual(ctx context.Context, path string, v *vdir) (bak.ID, error) {
	tree := &bak.Tree{}
	names := make([]string, 0, len(v.children))
	for k := range v.children {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		c := v.children[name]
		p := strings.TrimSuffix(path, "/") + "/" + name // snapshot path
		if c.node != nil {
			tree.Nodes = append(tree.Nodes, c.node)
			continue
		}
		id, err := a.saveVirtual(ctx, p, c)
		if err != nil {
			return bak.ID{}, err
		}
		// A folder on the way to an include is a folder in the snapshot, also
		// when it is a link on this system (/var and /tmp on macOS, /home on
		// some Linux): stored as a link, nothing below it would be restored.
		n := &bak.Node{Name: name, Type: bak.NodeDir, Mode: uint32(fs.ModeDir | 0o755), Subtree: &id}
		if fi, err := os.Stat(bak.LocalPath(p)); err == nil && fi.IsDir() {
			n = nodeFromInfo(name, fi)
			n.Subtree = &id
		}
		tree.Nodes = append(tree.Nodes, n)
	}
	return a.repo.SaveTree(ctx, tree)
}

// findPath follows an absolute local path down a snapshot's root tree.
func findPath(ctx context.Context, repo *repository.Repository, root *bak.Tree, path string) *bak.Node {
	parts := strings.Split(strings.Trim(bak.SnapshotPath(path), "/"), "/")
	t := root
	for i, p := range parts {
		n := t.Find(p)
		if n == nil {
			return nil
		}
		if i == len(parts)-1 {
			return n
		}
		if n.Subtree == nil {
			return nil
		}
		var err error
		if t, err = repo.LoadTree(ctx, *n.Subtree); err != nil {
			return nil
		}
	}
	return nil
}

// FindPath is findPath for other packages.
func FindPath(ctx context.Context, repo *repository.Repository, root *bak.Tree, path string) *bak.Node {
	return findPath(ctx, repo, root, path)
}
