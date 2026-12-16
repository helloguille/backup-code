package cfg

import (
	"os"
	"path/filepath"
)

// Name is the program's name: its command, folders, Keychain service and
// scheduled job. It was "bak": what still has that name is moved by
// MoveLegacy, and $BAK_* variables are still read.
const Name = "backup-code"

const legacyName = "bak"

// Env reads $BACKUP_CODE_<key>, or the older $BAK_<key>.
func Env(key string) string {
	if v := os.Getenv("BACKUP_CODE_" + key); v != "" {
		return v
	}
	return os.Getenv("BAK_" + key)
}

// MoveLegacy renames the folders the program kept under its old name:
// ~/.config/bak and ~/.local/state/bak (and its log). A folder set by an
// environment variable is left alone, and so is one the new name has.
func MoveLegacy() {
	h, err := os.UserHomeDir()
	if err != nil {
		return
	}
	move := func(dir string, overridden bool) {
		old, now := filepath.Join(dir, legacyName), filepath.Join(dir, Name)
		if overridden {
			return
		}
		if _, err := os.Stat(now); err == nil {
			return
		}
		if _, err := os.Stat(old); err == nil {
			_ = os.Rename(old, now)
		}
	}
	move(filepath.Join(h, ".config"), Env("HOME") != "" || Env("CONFIG") != "")
	move(filepath.Join(h, ".local", "state"), Env("STATE") != "")
	st := StateDir()
	if _, err := os.Stat(filepath.Join(st, Name+".log")); os.IsNotExist(err) {
		_ = os.Rename(filepath.Join(st, legacyName+".log"), filepath.Join(st, Name+".log"))
	}
}
