package bak

import (
	"fmt"
	"path/filepath"
	"strings"
)

// CheckName reports a snapshot entry's name that cannot be written as one
// file below a folder: empty, "." or "..", or holding a path separator (on
// Windows also a drive or a reserved name like NUL). A backup never stores
// such a name, so one means a damaged or forged snapshot; writing it could
// land outside the folder being restored.
func CheckName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || strings.ContainsRune(name, filepath.Separator) || !filepath.IsLocal(name) {
		return fmt.Errorf("unsafe file name %q in the snapshot", name)
	}
	return nil
}

// SnapshotPath turns a local absolute path into the slash path it has inside
// a snapshot. On macOS and Linux they are the same; on Windows the drive
// becomes the first folder, like restic: C:\Users\me → /C/Users/me.
func SnapshotPath(local string) string {
	if local == "" {
		return ""
	}
	vol := filepath.VolumeName(local)
	rest := filepath.ToSlash(strings.TrimPrefix(local, vol))
	if vol != "" {
		rest = "/" + strings.TrimSuffix(vol, ":") + "/" + strings.TrimPrefix(rest, "/")
	}
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}
	if len(rest) > 1 {
		rest = strings.TrimSuffix(rest, "/")
	}
	return rest
}

// LocalPath is the inverse of SnapshotPath on this system.
func LocalPath(snap string) string {
	if filepath.Separator == '/' {
		return snap
	}
	parts := strings.SplitN(strings.TrimPrefix(snap, "/"), "/", 2)
	if len(parts[0]) == 1 { // a drive letter
		p := parts[0] + `:\`
		if len(parts) == 2 {
			p += filepath.FromSlash(parts[1])
		}
		return p
	}
	return filepath.FromSlash(snap)
}
