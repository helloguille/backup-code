package ops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/helloguille/backup-code/internal/cfg"
)

func TestUnencryptedSetAndMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("BACKUP_CODE_STATE", filepath.Join(dir, "state"))
	t.Setenv("BACKUP_CODE_PASSWORD", "test-only-pw")
	src := filepath.Join(dir, "src")
	write := func(rel, text string) {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one")
	write("sub/b.txt", "two")
	store := filepath.Join(dir, "store")
	c := &cfg.Config{
		Storages: map[string]*cfg.Storage{"s": {Type: "local", Path: store}},
		Sets: map[string]*cfg.Set{"docs": {Include: []string{src},
			Targets: map[string]*cfg.Target{"s": {Schedule: "daily"}}}},
	}
	no := false
	c.Storages["s"].Encrypted = &no
	if !Initialised(c, "s") {
		t.Fatal("an unencrypted set needs no init")
	}
	backup := func() {
		t.Helper()
		if _, err := Backup(ctx, c, "docs", "s", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	backup()
	latest, err := LatestDir(c, "s", "docs")
	if err != nil {
		t.Fatal(err)
	}
	label := filepath.Join(latest, filepath.FromSlash(LatestLabel(src)))
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(label, rel))
		if err != nil {
			return "<missing>"
		}
		return string(b)
	}
	if read("a.txt") != "one" || read("sub/b.txt") != "two" {
		t.Fatalf("readable copy: a=%q b=%q", read("a.txt"), read("sub/b.txt"))
	}
	write("a.txt", "one, changed")
	os.Remove(filepath.Join(src, "sub", "b.txt"))
	write("c.txt", "three")
	time.Sleep(10 * time.Millisecond)
	backup()
	if read("a.txt") != "one, changed" || read("sub/b.txt") != "<missing>" || read("c.txt") != "three" {
		t.Fatalf("readable copy after changes: a=%q b=%q c=%q", read("a.txt"), read("sub/b.txt"), read("c.txt"))
	}
	if _, err := os.Stat(store); err == nil {
		t.Fatal("the password repository was created on an unencrypted storage")
	}

	// Set the storage up encrypted: backups wait until migrated.
	if _, err := Init(ctx, c, "s", "test-only-pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := Backup(ctx, c, "docs", "s", nil, nil); err == nil {
		t.Fatal("backup ran before the migration")
	}
	res, err := Migrate(ctx, c, "docs", "s", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Copied != 2 || res.Old != 2 {
		t.Fatalf("migrate: %+v", res)
	}
	if _, err := os.Stat(latest); err == nil {
		t.Fatal("the readable copy stayed after switching to encrypted")
	}
	snaps, err := Snapshots(ctx, c, "s")
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 4 {
		t.Fatalf("before removing the old ones: %d snapshots, want 4", len(snaps))
	}
	if n, err := RemoveMigrated(ctx, c, "docs", "s", nil); err != nil || n != 2 {
		t.Fatalf("remove old: %d, %v", n, err)
	}
	snaps, _ = Snapshots(ctx, c, "s")
	for _, sn := range snaps {
		if sn.Open {
			t.Fatal("an unencrypted snapshot is left")
		}
	}
	backup() // allowed again

	// Resume: a migration that stopped part way copies only the rest.
	c.Storages["s"].Encrypted = &no // back to unencrypted
	if res, err = Migrate(ctx, c, "docs", "s", nil); err != nil || res.Copied != 3 {
		t.Fatalf("migrate back: %+v %v", res, err)
	}
	open, err := OpenFor(ctx, c, "s", true, false)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := open.Snapshots(ctx)
	if err := open.RemoveSnapshot(ctx, list[0].ID()); err != nil {
		t.Fatal(err)
	}
	open.Close()
	_ = cfg.UpdateState(func(s *cfg.State) { s.Run(cfg.Pair{Set: "docs", Storage: "s"}.Key()).Open = false })
	if res, err = Migrate(ctx, c, "docs", "s", nil); err != nil || res.Copied != 1 || res.Skipped != 2 {
		t.Fatalf("resume: %+v %v", res, err)
	}
	if read("a.txt") != "one, changed" || read("c.txt") != "three" {
		t.Fatalf("readable copy after migrating back: a=%q c=%q", read("a.txt"), read("c.txt"))
	}
}
