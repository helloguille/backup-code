package ops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/repository"
)

// MigrateResult reports a migration of one set on one storage.
type MigrateResult struct {
	ToOpen   bool // to the no-password repository
	Copied   int  // snapshots copied now
	Skipped  int  // already there from an earlier run
	Old      int  // snapshots of the set still in the old repository
	Files    int64
	Bytes    int64
	Location string // the readable copy, when one was made
}

// Migrate copies a set's snapshots on a storage into the repository the
// storage's encryption now asks for (the no-password one, or the password one), oldest
// first, with their times, paths and summaries. Data is re-encrypted with
// the other repository's key. Snapshots already copied by an earlier run are
// skipped, so it can be run again after an interruption. Each copy is
// checked (every file's data is in the new repository, file count and size
// match) before the next. The old snapshots stay until RemoveMigrated.
func Migrate(ctx context.Context, c *cfg.Config, set, stName string, logf Logf) (*MigrateResult, error) {
	s, ok := c.Sets[set]
	if !ok {
		return nil, fmt.Errorf("no set called %q", set)
	}
	if _, ok := s.Targets[stName]; !ok {
		return nil, fmt.Errorf("set %q has no target %q", set, stName)
	}
	toOpen := c.Storages[stName].Open()
	res := &MigrateResult{ToOpen: toOpen}
	unlock, err := cfg.LockStorage(stName)
	if err != nil {
		return nil, err
	}
	defer unlock()

	src, err := OpenFor(ctx, c, stName, !toOpen, false)
	if err != nil {
		return nil, fmt.Errorf("opening the %s repository: %w", kindWord(!toOpen), err)
	}
	defer src.Close()
	dst, err := OpenFor(ctx, c, stName, toOpen, true)
	if err != nil {
		return nil, fmt.Errorf("opening the %s repository: %w", kindWord(toOpen), err)
	}
	defer dst.Close()

	srcSnaps, err := src.Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	dstSnaps, err := dst.Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	have := map[int64]*bak.Snapshot{}
	for _, sn := range dstSnaps.OfSet(set) {
		have[sn.Time.UnixNano()] = sn
	}
	todo := srcSnaps.OfSet(set) // newest first
	res.Old = len(todo)
	cp := &copier{src: src, dst: dst, data: map[bak.ID]bak.ID{}, trees: map[bak.ID]bak.ID{}}
	var parent *bak.Snapshot
	var last *bak.Snapshot
	for i := len(todo) - 1; i >= 0; i-- {
		sn := todo[i]
		if got := have[sn.Time.UnixNano()]; got != nil {
			res.Skipped++
			parent, last = got, got
			continue
		}
		logf.log("copying %s %s (%d of %d)", sn.ID().Str(), sn.Time.Local().Format("2006-01-02 15:04"), len(todo)-i, len(todo))
		tree, err := cp.tree(ctx, sn.Tree)
		if err != nil {
			return res, err
		}
		if err := dst.Flush(ctx); err != nil {
			return res, err
		}
		files, bytes, err := countCheck(ctx, dst, tree)
		if err != nil {
			return res, fmt.Errorf("check of the copy of %s: %w", sn.ID().Str(), err)
		}
		wantFiles, wantBytes, err := countCheck(ctx, src, sn.Tree)
		if err != nil {
			return res, err
		}
		if files != wantFiles || bytes != wantBytes {
			return res, fmt.Errorf("copy of %s does not match: %d files %s, the original has %d files %s",
				sn.ID().Str(), files, HumanBytes(bytes), wantFiles, HumanBytes(wantBytes))
		}
		n := &bak.Snapshot{Time: sn.Time, Tree: tree, Set: sn.Set, Paths: sn.Paths, Hostname: sn.Hostname,
			Username: sn.Username, Summary: sn.Summary}
		if parent != nil {
			id := parent.ID()
			n.Parent = &id
		}
		if err := dst.SaveSnapshot(ctx, n); err != nil {
			return res, err
		}
		res.Copied++
		res.Files, res.Bytes = files, bytes
		parent, last = n, n
	}
	key := cfg.Pair{Set: set, Storage: stName}.Key()
	_ = cfg.UpdateState(func(st *cfg.State) {
		r := st.Run(key)
		r.Open = toOpen
		if strings.Contains(r.LastError, " migrate ") { // the backups refused while it waited
			r.LastError, r.LastErrorAt = "", time.Time{}
		}
	})
	if err := WriteManifest(ctx, c, stName, dst); err != nil {
		logf.log("warning: manifest not written: %v", err)
	}
	if !toOpen { // encrypted now: no readable copy may stay behind
		if dir, err := LatestDir(c, stName, set); err == nil && dir != "" {
			if _, err := os.Stat(dir); err == nil {
				if err := os.RemoveAll(dir); err != nil {
					return res, fmt.Errorf("removing the readable copy %s: %w", dir, err)
				}
				logf.log("readable copy removed: %s", dir)
				parent := filepath.Dir(dir) // the last one: the folder goes too
				if des, _ := os.ReadDir(parent); len(des) == 1 && des[0].Name() == "README.txt" {
					_ = os.RemoveAll(parent)
				}
			}
		}
	}
	if toOpen && last != nil {
		if dir, err := UpdateLatest(ctx, c, stName, dst, last); err != nil {
			logf.log("warning: readable copy not made: %v", err)
		} else {
			res.Location = dir
		}
	}
	return res, nil
}

// RemoveMigrated forgets a set's snapshots in the repository it no longer
// uses and prunes it. Only after Migrate, which leaves them in place.
func RemoveMigrated(ctx context.Context, c *cfg.Config, set, stName string, logf Logf) (int, error) {
	unlock, err := cfg.LockStorage(stName)
	if err != nil {
		return 0, err
	}
	defer unlock()
	old, err := OpenFor(ctx, c, stName, !c.Storages[stName].Open(), false)
	if err != nil {
		return 0, err
	}
	defer old.Close()
	snaps, err := old.Snapshots(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, sn := range snaps.OfSet(set) {
		if err := old.RemoveSnapshot(ctx, sn.ID()); err != nil {
			return n, err
		}
		n++
	}
	if n > 0 {
		if _, err := prune(ctx, old, logf); err != nil {
			return n, err
		}
		if err := WriteManifest(ctx, c, stName, old); err != nil {
			logf.log("warning: manifest not written: %v", err)
		}
	}
	return n, nil
}

// copier rewrites trees from one repository into another. Blob IDs are keyed
// by each repository's key, so every tree is rebuilt with the new IDs.
type copier struct {
	src, dst    *repository.Repository
	data, trees map[bak.ID]bak.ID // source ID → destination ID, for what is already copied
}

func (cp *copier) tree(ctx context.Context, id bak.ID) (bak.ID, error) {
	if n, ok := cp.trees[id]; ok {
		return n, nil
	}
	t, err := cp.src.LoadTree(ctx, id)
	if err != nil {
		return bak.ID{}, err
	}
	out := &bak.Tree{Nodes: make([]*bak.Node, len(t.Nodes))}
	for i, n := range t.Nodes {
		nn := *n
		switch {
		case n.Subtree != nil:
			sub, err := cp.tree(ctx, *n.Subtree)
			if err != nil {
				return bak.ID{}, err
			}
			nn.Subtree = &sub
		case len(n.Content) > 0:
			nn.Content = make([]bak.ID, len(n.Content))
			for j, c := range n.Content {
				if nn.Content[j], err = cp.blob(ctx, c); err != nil {
					return bak.ID{}, err
				}
			}
		}
		out.Nodes[i] = &nn
	}
	nid, err := cp.dst.SaveTree(ctx, out)
	if err != nil {
		return bak.ID{}, err
	}
	cp.trees[id] = nid
	return nid, nil
}

func (cp *copier) blob(ctx context.Context, id bak.ID) (bak.ID, error) {
	if n, ok := cp.data[id]; ok {
		return n, nil
	}
	plain, err := cp.src.LoadBlob(ctx, bak.DataBlob, id)
	if err != nil {
		return bak.ID{}, err
	}
	nid, _, err := cp.dst.SaveBlob(ctx, bak.DataBlob, plain)
	if err != nil {
		return bak.ID{}, err
	}
	cp.data[id] = nid
	return nid, nil
}

// countCheck walks a snapshot tree: every tree loads and every file's data
// is in the index. It returns the number of files and their size.
func countCheck(ctx context.Context, repo *repository.Repository, id bak.ID) (files, bytes int64, err error) {
	t, err := repo.LoadTree(ctx, id)
	if err != nil {
		return 0, 0, err
	}
	for _, n := range t.Nodes {
		switch {
		case n.Subtree != nil:
			f, b, err := countCheck(ctx, repo, *n.Subtree)
			if err != nil {
				return 0, 0, err
			}
			files, bytes = files+f, bytes+b
		case n.Type == bak.NodeFile:
			for _, c := range n.Content {
				if !repo.Index().Has(bak.BlobHandle{ID: c, Type: bak.DataBlob}) {
					return 0, 0, fmt.Errorf("%s: data %s missing", n.Name, c.Str())
				}
			}
			files, bytes = files+1, bytes+int64(n.Size)
		}
	}
	return files, bytes, nil
}
