package ops

import (
	"fmt"
	"sort"
	"strings"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/volume"
)

// alone reports whether a storage is the only one on its disk: only then
// do the two share one name.
func alone(c *cfg.Config, storage string) bool {
	st := c.Storages[storage]
	return st.OnDisk() && len(c.StoragesOn(st.UUID)) == 1
}

// RenameStorage gives a storage a new name everywhere backup-code keeps it: the
// config (the storage and the sets' targets), its keyring password and its
// backup history. A storage alone on a disk carries the disk's name, so the
// disk is renamed first, and when that cannot be done (unplugged, not
// allowed) nothing changes. The snapshots are not touched: a repository
// does not know its storage's name.
func RenameStorage(c *cfg.Config, old, name string) error {
	st := c.Storages[old]
	if st == nil {
		return fmt.Errorf("no storage called %q (have: %s)", old, strings.Join(c.StorageNames(), ", "))
	}
	if p := cfg.NameProblem(name); p != "" {
		return fmt.Errorf("name %q: %s", name, p)
	}
	if name == old {
		return nil
	}
	if c.Storages[name] != nil || c.SkipDisks[name] != nil {
		return fmt.Errorf("the name %q is taken", name)
	}
	unlock, err := cfg.LockStorage(old)
	if err != nil {
		return err
	}
	defer unlock()

	if alone(c, old) { // the disk first: if it says no, nothing changed
		in, ok := volume.Find(st.UUID)
		if !ok {
			return fmt.Errorf("plug in disk %s first: its name changes too, so the two stay one name", old)
		}
		if in.Name != name {
			if err := volume.Rename(in.Mount, name); err != nil {
				return err
			}
		}
	}
	if err := cfg.CopyPassword(old, name); err != nil {
		return fmt.Errorf("copying the password in the keyring: %w", err)
	}
	c.Storages[name] = st
	delete(c.Storages, old)
	for _, set := range c.Sets {
		if set != nil && set.Targets[old] != nil {
			set.Targets[name] = set.Targets[old]
			delete(set.Targets, old)
		}
	}
	if err := cfg.Save(c); err != nil {
		cfg.DropPassword(name)
		return err
	}
	_ = cfg.UpdateState(func(s *cfg.State) {
		for k, r := range s.Runs {
			if set, st, ok := strings.Cut(k, "|"); ok && st == old {
				s.Runs[set+"|"+name] = r
				delete(s.Runs, k)
			}
		}
		if v := s.Verify[old]; v != nil {
			s.Verify[name] = v
			delete(s.Verify, old)
		}
	})
	cfg.DropPassword(old)
	return nil
}

// followDiskNames renames each plugged-in disk's storage, or skip disk,
// after the disk, when it was renamed in Finder meanwhile. It returns what
// it renamed, as "old → new".
func followDiskNames(c *cfg.Config, source string) []string {
	var done []string
	for _, old := range c.StorageNames() {
		st := c.Storages[old]
		if !alone(c, old) {
			continue
		}
		in, ok := volume.Find(st.UUID)
		if !ok || !free(c, in.Name) {
			continue
		}
		if err := RenameStorage(c, old, in.Name); err != nil {
			continue // busy (a backup is running): the next look tries again
		}
		Journal(source, "storage %s renamed %s, after its disk", old, in.Name)
		done = append(done, old+" → "+in.Name)
	}
	var moved []string
	for _, old := range keys(c.SkipDisks) {
		d := c.SkipDisks[old]
		if in, ok := volume.Find(d.UUID); ok && free(c, in.Name) {
			c.SkipDisks[in.Name] = d
			delete(c.SkipDisks, old)
			moved = append(moved, old+" → "+in.Name)
		}
	}
	if len(moved) > 0 && cfg.Save(c) == nil {
		for _, m := range moved {
			Journal(source, "disk %s, after its name", m)
		}
		done = append(done, moved...)
	}
	return done
}

// free reports whether a disk's name can become a storage's or skip disk's.
func free(c *cfg.Config, name string) bool {
	return cfg.NameProblem(name) == "" && c.Storages[name] == nil && c.SkipDisks[name] == nil
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// EjectDisk ejects a registered disk (a disk storage or a skip disk) so it
// can be unplugged, once no backup-code run is writing to it.
func EjectDisk(c *cfg.Config, name string) error {
	var uuid string
	switch {
	case c.Storages[name].OnDisk():
		uuid = c.Storages[name].UUID
	case c.SkipDisks[name] != nil:
		uuid = c.SkipDisks[name].UUID
	default:
		return fmt.Errorf("no disk called %q (have: %s)", name, strings.Join(c.DiskNames(), ", "))
	}
	in, ok := volume.Find(uuid)
	if !ok {
		return fmt.Errorf("disk %s is not plugged in", name)
	}
	for _, st := range c.StoragesOn(uuid) {
		unlock, err := cfg.LockStorage(st)
		if err != nil {
			return fmt.Errorf("disk %s is in use: %w; eject it when that finishes", name, err)
		}
		defer unlock()
	}
	return volume.Eject(in.Mount)
}
