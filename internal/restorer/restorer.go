// Package restorer writes a snapshot (or part of it) back to disk.
package restorer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/repository"
)

// Stats counts what was restored.
type Stats struct {
	Files, Dirs, Bytes atomic.Int64
}

// Restore writes the snapshot below target, keeping full paths: restoring
// /Users/me/code/shop to /tmp/r creates /tmp/r/Users/me/code/shop.
// include limits it to one absolute path (and everything below it).
func Restore(ctx context.Context, repo *repository.Repository, sn *bak.Snapshot, target, include string, st *Stats) error {
	include = strings.TrimRight(include, "/")
	if err := os.MkdirAll(target, 0o700); err != nil {
		return err
	}
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(4)
	// Folders get their mode and time last: a read-only folder must still
	// take its files, and writing into a folder changes its time.
	type dirMeta struct {
		path string
		mode fs.FileMode
		t    time.Time
	}
	var dirs []dirMeta

	var walk func(tree bak.ID, rel string) error
	walk = func(tree bak.ID, rel string) error {
		t, err := repo.LoadTree(ctx, tree)
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(t.Nodes))
		for _, n := range t.Nodes {
			if err := bak.CheckName(n.Name); err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			if seen[n.Name] { // two entries, one name: one could be a link the other is written through
				return fmt.Errorf("%s: %q is listed twice", rel, n.Name)
			}
			seen[n.Name] = true
			p := rel + "/" + n.Name
			wanted := include == "" || p == include || strings.HasPrefix(p, include+"/") || strings.HasPrefix(include, p+"/")
			if !wanted {
				continue
			}
			dst := filepath.Join(target, filepath.FromSlash(p))
			inside := include == "" || p == include || strings.HasPrefix(p, include+"/")
			kind := n.Type
			if n.Subtree != nil { // older snapshots stored a linked folder on the way to an include as a link
				kind = bak.NodeDir
			}
			switch kind {
			case bak.NodeDir:
				if err := makeDir(dst); err != nil {
					return err
				}
				if n.Subtree != nil {
					if err := walk(*n.Subtree, p); err != nil {
						return err
					}
				}
				dirs = append(dirs, dirMeta{dst, fs.FileMode(n.Mode).Perm(), n.ModTime})
				st.Dirs.Add(1)
			case bak.NodeSymlink:
				if !inside {
					continue
				}
				if err := removeOld(dst); err != nil {
					return err
				}
				if err := os.Symlink(n.LinkTarget, dst); err != nil {
					return fmt.Errorf("%w (on Windows, links need Developer Mode or an administrator)", err)
				}
			case bak.NodeFile:
				if !inside {
					continue
				}
				g.Go(func() error { return restoreFile(ctx, repo, n, dst, st) })
			}
		}
		return nil
	}
	if err := walk(sn.Tree, ""); err != nil {
		_ = g.Wait()
		return err
	}
	if err := g.Wait(); err != nil {
		return err
	}
	for _, d := range dirs { // deepest first, after their files
		_ = os.Chmod(d.path, d.mode)
		_ = os.Chtimes(d.path, d.t, d.t)
	}
	return nil
}

// makeDir creates the folder dst. A file in its place is replaced. A link
// to a folder that is already there is the user's own and is followed, as
// when restoring to the original place below /var or /tmp on macOS; a
// snapshot cannot plant one, since no name comes twice in a folder.
func makeDir(dst string) error {
	if fi, err := os.Stat(dst); err == nil && !fi.IsDir() {
		if err := os.Remove(dst); err != nil {
			return err
		}
	} else if err != nil {
		_ = os.Remove(dst) // a link to nowhere, if anything
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	// a folder restored read-only before must take files again
	if fi, err := os.Stat(dst); err == nil && fi.Mode().Perm()&0o700 != 0o700 {
		_ = os.Chmod(dst, fi.Mode().Perm()|0o700)
	}
	return nil
}

// removeOld removes the file or link at dst, if any: a read-only file
// could not be written over, and a link would be written through. A folder
// with content is left, and reported.
func removeOld(dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func restoreFile(ctx context.Context, repo *repository.Repository, n *bak.Node, dst string, st *Stats) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err := removeOld(dst); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	for _, id := range n.Content {
		data, err := repo.LoadBlob(ctx, bak.DataBlob, id)
		if err != nil {
			f.Close()
			return fmt.Errorf("%s: %w", dst, err)
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return err
		}
		st.Bytes.Add(int64(len(data)))
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = os.Chmod(dst, fs.FileMode(n.Mode).Perm())
	_ = os.Chtimes(dst, n.ModTime, n.ModTime)
	st.Files.Add(1)
	return nil
}
