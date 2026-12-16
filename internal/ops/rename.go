package ops

import (
	"fmt"
	"strings"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/volume"
)

// storagesOn lists the storages on a registered disk, by name.
func storagesOn(c *cfg.Config, vol string) []string {
	var names []string
	for _, n := range c.StorageNames() {
		if st := c.Storages[n]; vol != "" && st != nil && st.Type == "local" && st.Volume == vol {
			names = append(names, n)
		}
	}
	return names
}

// StorageOn gives the storage on a registered disk, or "" for a disk
// with none (backup media) or with several.
func StorageOn(c *cfg.Config, vol string) string {
	if names := storagesOn(c, vol); len(names) == 1 {
		return names[0]
	}
	return ""
}

// diskOf gives the registered disk a storage lives on, and whether it is
// the only storage there: only then do the two share one name.
func diskOf(c *cfg.Config, storage string) (key string, v *cfg.Volume, only bool) {
	st := c.Storages[storage]
	if st == nil || st.Type != "local" || c.Volumes[st.Volume] == nil {
		return "", nil, false
	}
	return st.Volume, c.Volumes[st.Volume], StorageOn(c, st.Volume) == storage
}

// RenameStorage gives a storage a new name everywhere backup-code keeps it: the
// config (the storage, the sets' targets and the disk it lives on), its
// Keychain password and its backup history. A storage on a disk carries
// the disk's name, so the disk is renamed first, and when that cannot be
// done (unplugged, not allowed) nothing changes. The snapshots are not
// touched: a repository does not know its storage's name.
func RenameStorage(c *cfg.Config, old, name string) error {
	if c.Storages[old] == nil {
		return fmt.Errorf("no storage called %q (have: %s)", old, strings.Join(c.StorageNames(), ", "))
	}
	if p := cfg.NameProblem(name); p != "" {
		return fmt.Errorf("name %q: %s", name, p)
	}
	if name == old {
		return nil
	}
	if c.Storages[name] != nil {
		return fmt.Errorf("a storage called %q already exists", name)
	}
	volKey, vol, only := diskOf(c, old)
	if vol != nil {
		if o := c.Volumes[name]; o != nil && o != vol {
			return fmt.Errorf("a disk called %q is already registered", name)
		}
	}
	unlock, err := cfg.LockStorage(old)
	if err != nil {
		return err
	}
	defer unlock()

	if vol != nil && only && vol.Label != name { // the disk first: if it says no, nothing changed
		in, ok := volume.Find(vol.UUID)
		if !ok {
			return fmt.Errorf("plug in disk %s first: its name changes too, so the two stay one name", vol.Label)
		}
		if in.Name != name {
			if err := volume.Rename(in.Mount, name); err != nil {
				return err
			}
		}
		vol.Label = name
	}
	if err := cfg.CopyPassword(old, name); err != nil {
		return fmt.Errorf("copying the password in the Keychain: %w", err)
	}

	c.Storages[name] = c.Storages[old]
	delete(c.Storages, old)
	for _, set := range c.Sets {
		if set != nil && set.Targets[old] != nil {
			set.Targets[name] = set.Targets[old]
			delete(set.Targets, old)
		}
	}
	if vol != nil && only && volKey != name { // the disk's entry carries the name too
		c.Volumes[name] = vol
		delete(c.Volumes, volKey)
		c.Storages[name].Volume = name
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

// followDiskNames renames each storage that is alone on a disk after the
// disk: its name now if it is plugged in (renamed in Finder meanwhile), or
// the one it had when last seen. It returns what it renamed, as "old → new".
func followDiskNames(c *cfg.Config, source string) []string {
	var done []string
	for _, old := range c.StorageNames() {
		_, vol, only := diskOf(c, old)
		if vol == nil || !only {
			continue
		}
		label := vol.Label
		if in, ok := volume.Find(vol.UUID); ok {
			label = in.Name
			vol.Label = label // RenameStorage then has nothing to rename on the disk
		}
		if label == old || cfg.NameProblem(label) != "" || c.Storages[label] != nil {
			continue
		}
		if err := RenameStorage(c, old, label); err != nil {
			continue // busy (a backup is running): the next look tries again
		}
		Journal(source, "storage %s renamed %s, after its disk", old, label)
		done = append(done, old+" → "+label)
	}
	// A disk without a storage (backup media) has only its entry to rename.
	var moved []string
	for _, key := range c.VolumeNames() {
		v := c.Volumes[key]
		if in, ok := volume.Find(v.UUID); ok {
			v.Label = in.Name
		}
		if v.Label == key || len(storagesOn(c, key)) > 0 || cfg.NameProblem(v.Label) != "" ||
			c.Volumes[v.Label] != nil || c.Storages[v.Label] != nil {
			continue
		}
		c.Volumes[v.Label] = v
		delete(c.Volumes, key)
		moved = append(moved, key+" → "+v.Label)
	}
	if len(moved) > 0 && cfg.Save(c) == nil {
		for _, m := range moved {
			Journal(source, "disk %s, after its name", m)
		}
		done = append(done, moved...)
	}
	return done
}
