package archiver

import "io/fs"

// inode is not available from a FileInfo on Windows; size and modification
// time alone decide whether a file changed.
func inode(fs.FileInfo) uint64 { return 0 }
