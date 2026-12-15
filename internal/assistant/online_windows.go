package assistant

import (
	"io/fs"
	"syscall"
)

// onlineOnly reports a cloud placeholder (OneDrive, Google Drive, Dropbox
// "online-only" files): content is fetched only when opened.
func onlineOnly(fi fs.FileInfo) bool {
	const recallOnDataAccess, offline = 0x400000, 0x1000
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(recallOnDataAccess|offline) != 0
}
