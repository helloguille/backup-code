//go:build !windows

package archiver

import (
	"io/fs"
	"syscall"
)

// inode helps tell a replaced file from an unchanged one.
func inode(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}
