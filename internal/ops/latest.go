package ops

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/repository"
)

const latestReadme = `Readable copies made by backup-code.

Each folder here is the latest backup of one set on this unencrypted storage,
as plain files: open them with any program. Older versions are in the
repository next to this folder; browse or restore them with backup-code (Snapshots
tab, or backup-code restore). This folder is rebuilt from the repository after every
backup, so changes made here are overwritten.
`

// LatestDir is the readable copy of a set on a storage, or "" when the
// storage keeps none (only disks and local folders do).
func LatestDir(c *cfg.Config, stName, set string) (string, error) {
	st, err := storage(c, stName)
	if err != nil || !st.IsFolder() {
		return "", err
	}
	root, err := LocalPath(st.LatestVariant())
	if err != nil {
		return "", err
	}
	return filepath.Join(root, set), nil
}

// LatestLabel is where an include folder goes inside the readable copy:
// relative to the home folder when it is in it (code/shop), else the
// whole path with the drive as a folder (C/Data, opt/srv).
func LatestLabel(include string) string {
	if h, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(h, include); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return strings.TrimPrefix(bak.SnapshotPath(include), "/")
}

// UpdateLatest makes the set's readable copy match sn: files whose size and
// time match are left alone, the rest are written, and whatever is no
// longer in the snapshot is removed. It returns the folder ("" if the
// storage keeps no readable copy).
func UpdateLatest(ctx context.Context, c *cfg.Config, stName string, repo *repository.Repository, sn *bak.Snapshot) (string, error) {
	dir, err := LatestDir(c, stName, sn.Set)
	if err != nil || dir == "" {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	readme := filepath.Join(filepath.Dir(dir), "README.txt")
	if _, err := os.Stat(readme); err != nil {
		_ = os.WriteFile(readme, []byte(latestReadme), 0o644)
	}
	root, err := repo.LoadTree(ctx, sn.Tree)
	if err != nil {
		return "", err
	}
	labels := map[string]bool{}
	for _, p := range sn.Paths {
		label := LatestLabel(p)
		labels[label] = true
		n := archiver.FindPath(ctx, repo, root, p)
		dst := filepath.Join(dir, filepath.FromSlash(label))
		if n == nil {
			continue // left out entirely (a policy): removed below
		}
		if err := syncNode(ctx, repo, n, dst); err != nil {
			return dir, err
		}
	}
	return dir, pruneOutside(dir, "", labels)
}

// syncNode makes dst match the snapshot node n.
func syncNode(ctx context.Context, repo *repository.Repository, n *bak.Node, dst string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fi, statErr := os.Lstat(dst)
	switch n.Type {
	case bak.NodeDir:
		if statErr == nil && !fi.IsDir() {
			_ = os.RemoveAll(dst)
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		keep := map[string]bool{}
		if n.Subtree != nil {
			t, err := repo.LoadTree(ctx, *n.Subtree)
			if err != nil {
				return err
			}
			for _, child := range t.Nodes {
				if err := bak.CheckName(child.Name); err != nil {
					return fmt.Errorf("%s: %w", dst, err)
				}
				keep[child.Name] = true
				if err := syncNode(ctx, repo, child, filepath.Join(dst, child.Name)); err != nil {
					return err
				}
			}
		}
		des, _ := os.ReadDir(dst)
		for _, de := range des {
			if !keep[de.Name()] {
				_ = os.RemoveAll(filepath.Join(dst, de.Name()))
			}
		}
		_ = os.Chtimes(dst, n.ModTime, n.ModTime)
	case bak.NodeSymlink:
		if statErr == nil {
			if t, err := os.Readlink(dst); err == nil && t == n.LinkTarget {
				return nil
			}
			_ = os.RemoveAll(dst)
		}
		_ = os.Symlink(n.LinkTarget, dst) // not possible everywhere (Windows): skipped
	case bak.NodeFile:
		if statErr == nil && fi.Mode().IsRegular() && fi.Size() == int64(n.Size) && fi.ModTime().Equal(n.ModTime) {
			return nil
		}
		if statErr == nil {
			_ = os.RemoveAll(dst)
		}
		tmp := filepath.Join(filepath.Dir(dst), ".bak-tmp-"+n.Name)
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		for _, id := range n.Content {
			data, err := repo.LoadBlob(ctx, bak.DataBlob, id)
			if err == nil {
				_, err = f.Write(data)
			}
			if err != nil {
				f.Close()
				os.Remove(tmp)
				return fmt.Errorf("%s: %w", dst, err)
			}
		}
		if err := f.Close(); err != nil {
			os.Remove(tmp)
			return err
		}
		_ = os.Chmod(tmp, fs.FileMode(n.Mode).Perm())
		_ = os.Chtimes(tmp, n.ModTime, n.ModTime)
		return os.Rename(tmp, dst)
	}
	return nil
}

// pruneOutside removes what is in dir but neither an include folder (a
// label) nor on the way to one: folders left from an include that was
// removed from the set.
func pruneOutside(dir, rel string, labels map[string]bool) error {
	des, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	for _, de := range des {
		p := de.Name()
		if rel != "" {
			p = rel + "/" + p
		}
		if labels[p] {
			continue
		}
		ancestor := false
		for l := range labels {
			if strings.HasPrefix(l, p+"/") {
				ancestor = true
				break
			}
		}
		if ancestor && de.IsDir() {
			if err := pruneOutside(dir, p, labels); err != nil {
				return err
			}
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, filepath.FromSlash(p)))
	}
	return nil
}

// NeedsMigration reports whether a set's snapshots on a storage are in the
// other repository than the storage's encryption now says: the last backup
// went to one, and the storage was set up again the other way since.
func NeedsMigration(c *cfg.Config, storage string, run *cfg.RunState) bool {
	return run != nil && !run.LastSuccess.IsZero() && run.Open != c.Storages[storage].Open()
}

func kindWord(open bool) string {
	if open {
		return "unencrypted"
	}
	return "encrypted"
}
