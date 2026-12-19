package restorer_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/backend/local"
	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/filter"
	"github.com/helloguille/backup-code/internal/repository"
	"github.com/helloguille/backup-code/internal/restorer"
)

func newRepo(t *testing.T) *repository.Repository {
	t.Helper()
	be, err := local.Open(filepath.Join(t.TempDir(), "repo"), true)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := repository.Init(context.Background(), be, "a long password")
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func write(t *testing.T, p, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// A backup restores byte for byte, also over an earlier restore of it,
// with read-only files and a read-only folder in it (as .git has).
func TestBackupRestoreTwice(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	src := filepath.Join(t.TempDir(), "src")
	write(t, filepath.Join(src, "a.txt"), "alpha", 0o644)
	write(t, filepath.Join(src, "sub", "readonly.txt"), "beta", 0o444)
	write(t, filepath.Join(src, "locked", "c.txt"), strings.Repeat("gamma", 1000), 0o444)
	if err := os.Chmod(filepath.Join(src, "locked"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(src, "locked"), 0o755) })

	rules, err := filter.New([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err := archiver.New(repo, archiver.Options{Rules: rules}).Snapshot(ctx, []string{src})
	if err != nil {
		t.Fatal(err)
	}
	sn := &bak.Snapshot{Time: time.Now(), Tree: tree, Set: "s", Paths: []string{src}}

	target := filepath.Join(t.TempDir(), "out")
	t.Cleanup(func() { // the restored read-only folder, so the temp dir can go
		_ = filepath.WalkDir(target, func(p string, d os.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	for round := 1; round <= 2; round++ {
		var st restorer.Stats
		if err := restorer.Restore(ctx, repo, sn, target, "", &st); err != nil {
			t.Fatalf("restore %d: %v", round, err)
		}
		if st.Files.Load() != 3 {
			t.Fatalf("restore %d: %d files, want 3", round, st.Files.Load())
		}
	}
	base := filepath.Join(target, filepath.FromSlash(bak.SnapshotPath(src)))
	for name, want := range map[string]string{"a.txt": "alpha", "sub/readonly.txt": "beta", "locked/c.txt": strings.Repeat("gamma", 1000)} {
		got, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s: got %d bytes (%v), want %d", name, len(got), err, len(want))
		}
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(base, "locked")); err != nil || fi.Mode().Perm() != 0o555 {
			t.Errorf("locked: mode %v (%v), want 0555", fi.Mode().Perm(), err)
		}
	}
}

// A snapshot whose tree names a file "../x" (damaged or forged: a backup
// never writes one) is refused, and nothing lands outside the target.
func TestRestoreRefusesUnsafeNames(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"..", "../escaped", "a/b", ""} {
		repo := newRepo(t)
		blob, _, err := repo.SaveBlob(ctx, bak.DataBlob, []byte("payload"))
		if err != nil {
			t.Fatal(err)
		}
		tree, err := repo.SaveTree(ctx, &bak.Tree{Nodes: []*bak.Node{{Name: name, Type: bak.NodeFile, Mode: 0o644, Size: 7, Content: []bak.ID{blob}}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		parent := t.TempDir()
		target := filepath.Join(parent, "out")
		err = restorer.Restore(ctx, repo, &bak.Snapshot{Tree: tree}, target, "", &restorer.Stats{})
		if err == nil {
			t.Errorf("name %q: restored without an error", name)
		}
		if _, err := os.Stat(filepath.Join(parent, "escaped")); err == nil {
			t.Errorf("name %q: a file was written outside the target", name)
		}
	}
}

// A link and a folder under one name: the folder's files must not be
// written through the link.
func TestRestoreRefusesDuplicateNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a privilege on Windows")
	}
	ctx := context.Background()
	repo := newRepo(t)
	outside := t.TempDir()
	blob, _, _ := repo.SaveBlob(ctx, bak.DataBlob, []byte("payload"))
	inner, _ := repo.SaveTree(ctx, &bak.Tree{Nodes: []*bak.Node{{Name: "planted", Type: bak.NodeFile, Mode: 0o644, Size: 7, Content: []bak.ID{blob}}}})
	tree, err := repo.SaveTree(ctx, &bak.Tree{Nodes: []*bak.Node{
		{Name: "x", Type: bak.NodeSymlink, LinkTarget: outside},
		{Name: "x", Type: bak.NodeDir, Mode: uint32(os.ModeDir | 0o755), Subtree: &inner},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	err = restorer.Restore(ctx, repo, &bak.Snapshot{Tree: tree}, filepath.Join(t.TempDir(), "out"), "", &restorer.Stats{})
	if err == nil {
		t.Error("restored a tree with one name twice")
	}
	if _, err := os.Stat(filepath.Join(outside, "planted")); err == nil {
		t.Error("a file was written through the link, outside the target")
	}
}
