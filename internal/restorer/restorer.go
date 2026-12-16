// Package restorer writes a snapshot (or part of it) back to disk.
package restorer

import (
	"context"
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
	type dirTime struct {
		path string
		t    time.Time
	}
	var dirs []dirTime

	var walk func(tree bak.ID, rel string) error
	walk = func(tree bak.ID, rel string) error {
		t, err := repo.LoadTree(ctx, tree)
		if err != nil {
			return err
		}
		for _, n := range t.Nodes {
			p := rel + "/" + n.Name
			wanted := include == "" || p == include || strings.HasPrefix(p, include+"/") || strings.HasPrefix(include, p+"/")
			if !wanted {
				continue
			}
			dst := filepath.Join(target, filepath.FromSlash(p))
			inside := include == "" || p == include || strings.HasPrefix(p, include+"/")
			switch n.Type {
			case bak.NodeDir:
				if err := os.MkdirAll(dst, 0o700); err != nil {
					return err
				}
				if n.Subtree != nil {
					if err := walk(*n.Subtree, p); err != nil {
						return err
					}
				}
				_ = os.Chmod(dst, fs.FileMode(n.Mode).Perm())
				dirs = append(dirs, dirTime{dst, n.ModTime})
				st.Dirs.Add(1)
			case bak.NodeSymlink:
				if !inside {
					continue
				}
				_ = os.Remove(dst)
				if err := os.Symlink(n.LinkTarget, dst); err != nil {
					return err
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
	for i := len(dirs) - 1; i >= 0; i-- { // deepest first, after their files
		_ = os.Chtimes(dirs[i].path, dirs[i].t, dirs[i].t)
	}
	return nil
}

func restoreFile(ctx context.Context, repo *repository.Repository, n *bak.Node, dst string, st *Stats) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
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
