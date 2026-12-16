package ops

import (
	"os"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/cfg"
)

// Tidy keeps the config in step with the disks, before anything else
// reads it: storages follow their disk's name, and the folders the
// program kept on disks under its old name (bak, bak-open, bak-latest)
// get the new one once the disk is plugged in. It returns what it
// changed, as "old → new"; source is who runs it, for the log.
func Tidy(c *cfg.Config, source string) []string {
	done := followDiskNames(c, source)
	return append(done, moveLegacyFolders(c, source)...)
}

const legacyFolder = "bak"

func moveLegacyFolders(c *cfg.Config, source string) []string {
	var done []string
	changed := false
	for _, name := range c.StorageNames() {
		st := c.Storages[name]
		if st.Type != "local" {
			continue
		}
		if st.Volume != "" && st.Path == "" { // the old default: say it, so the new default does not move it
			st.Path, changed = legacyFolder, true
		}
		if filepath.Base(st.Path) != legacyFolder {
			continue
		}
		dir, err := LocalPath(c, st)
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
