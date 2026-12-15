//go:build !darwin && !windows

package assistant

import "io/fs"

// onlineOnly: Linux sync clients keep real files (or FUSE mounts), so
// there are no placeholders to detect.
func onlineOnly(fs.FileInfo) bool { return false }
