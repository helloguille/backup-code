// Package diff compares two snapshots. Folders whose tree ID is equal in
// both are identical and skipped without loading them, so comparing two
// backups of a large, mostly unchanged folder is fast.
package diff

import (
	"context"
	"sort"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/repository"
)

// Kind of change.
const (
	Added    = '+'
	Removed  = '-'
	Modified = 'M'
	TypeChg  = 'T'
)

// Change is one changed path.
type Change struct {
	Kind rune   `json:"kind"`
	Path string `json:"path"`
	Size int64  `json:"size"` // new size (old size for removals)
	Dir  bool   `json:"dir,omitempty"`
}

// Stats totals a diff.
type Stats struct {
	Added, Removed, Modified int
	AddedBytes, RemovedBytes int64
}

// Trees compares two root trees and calls fn for each change in path order.
// Added or removed folders are reported once, not file by file.
func Trees(ctx context.Context, repo *repository.Repository, a, b bak.ID, fn func(Change)) (Stats, error) {
	var st Stats
	var walk func(a, b *bak.ID, path string) error
	walk = func(a, b *bak.ID, path string) error {
		if a != nil && b != nil && *a == *b {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ta, tb := &bak.Tree{}, &bak.Tree{}
		var err error
		if a != nil {
			if ta, err = repo.LoadTree(ctx, *a); err != nil {
				return err
			}
		}
		if b != nil {
			if tb, err = repo.LoadTree(ctx, *b); err != nil {
				return err
			}
		}
		names := map[string]bool{}
		for _, n := range ta.Nodes {
			names[n.Name] = true
		}
		for _, n := range tb.Nodes {
			names[n.Name] = true
		}
		sorted := make([]string, 0, len(names))
		for n := range names {
			sorted = append(sorted, n)
		}
		sort.Strings(sorted)
		for _, name := range sorted {
			na, nb := ta.Find(name), tb.Find(name)
			p := path + "/" + name
			switch {
			case na == nil:
				size := treeSize(ctx, repo, nb)
				st.Added++
				st.AddedBytes += size
				fn(Change{Kind: Added, Path: p, Size: size, Dir: nb.Type == bak.NodeDir})
			case nb == nil:
				size := treeSize(ctx, repo, na)
				st.Removed++
				st.RemovedBytes += size
				fn(Change{Kind: Removed, Path: p, Size: size, Dir: na.Type == bak.NodeDir})
			case na.Type != nb.Type:
				st.Modified++
				fn(Change{Kind: TypeChg, Path: p, Size: int64(nb.Size)})
			case nb.Type == bak.NodeDir:
				if err := walk(na.Subtree, nb.Subtree, p); err != nil {
					return err
				}
			case !sameContent(na, nb):
				st.Modified++
				if nb.Size > na.Size {
					st.AddedBytes += int64(nb.Size - na.Size)
				} else {
					st.RemovedBytes += int64(na.Size - nb.Size)
				}
				fn(Change{Kind: Modified, Path: p, Size: int64(nb.Size)})
			}
		}
		return nil
	}
	return st, walk(&a, &b, "")
}

func sameContent(a, b *bak.Node) bool {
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

// treeSize totals a node (recursively for folders).
func treeSize(ctx context.Context, repo *repository.Repository, n *bak.Node) int64 {
	if n.Type != bak.NodeDir || n.Subtree == nil {
		return int64(n.Size)
	}
	t, err := repo.LoadTree(ctx, *n.Subtree)
	if err != nil {
		return 0
	}
	var s int64
	for _, c := range t.Nodes {
		s += treeSize(ctx, repo, c)
	}
	return s
}
