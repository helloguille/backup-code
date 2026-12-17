package ops

import (
	"os"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/cfg"
)

// Tidy keeps the config in step with the disks, before anything else
// reads it: a config in an older form is saved in the current one,
// storages follow their disk's name, and the folders the program kept on
// disks under its old name (bak, bak-open, bak-latest) get the new one
// once the disk is plugged in. It returns what it changed, as
// "old → new"; source is who runs it, for the log.
func Tidy(c *cfg.Config, source string) []string {
	if c.Upgraded() && cfg.Save(c) == nil {
		Journal(source, "config: disks are storages and encryption is a storage's (the volumes list and sets' encryption are gone)")
	}
	done := followDiskNames(c, source)
	recordSetups(c, source) // journalled; c changes in place
	return append(done, moveLegacyFolders(c, source)...)
}

// recordSetups writes "encrypted": true for storages set up with a
// password before the config kept it.
func recordSetups(c *cfg.Config, source string) {
	yes, changed := true, false
	for _, name := range c.StorageNames() {
		if st := c.Storages[name]; st.Encrypted == nil && cfg.HasPassword(name) {
			st.Encrypted, changed = &yes, true
			Journal(source, `storage %s: recorded "encrypted": true, as it was set up`, name)
		}
	}
	if changed {
		_ = cfg.Save(c) // tried again at the next start
	}
}

func moveLegacyFolders(c *cfg.Config, source string) []string {
	var done []string
	changed := false
	for _, name := range c.StorageNames() {
		st := c.Storages[name]
		if !st.OnDisk() || filepath.Base(st.Path) != cfg.LegacyFolder {
			continue
		}
		dir, err := LocalPath(st)
		if err != nil {
			continue // unplugged: when it is back
		}
		now := filepath.Join(filepath.Dir(dir), cfg.Name)
		if exists(now) {
			continue // both: leave them to the user
		}
		unlock, err := cfg.LockStorage(name)
		if err != nil {
			continue // a backup is running: the next look
		}
		ok := true
		for _, suffix := range []string{"", "-open", "-latest"} {
			if exists(dir+suffix) && os.Rename(dir+suffix, now+suffix) != nil {
				ok = false
			}
		}
		unlock()
		if !ok {
			continue
		}
		st.Path, changed = filepath.Join(filepath.Dir(st.Path), cfg.Name), true
		Journal(source, "storage %s: folder %s renamed %s", name, dir, filepath.Base(now))
		done = append(done, dir+" → "+filepath.Base(now))
	}
	if changed {
		_ = cfg.Save(c)
	}
	return done
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
