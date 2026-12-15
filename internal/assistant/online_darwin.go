package assistant

import (
	"io/fs"
	"syscall"
)

// onlineOnly reports a cloud placeholder: a file whose content is not on
// this Mac (SF_DATALESS, set by iCloud Drive and File Provider apps).
func onlineOnly(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Flags&0x40000000 != 0
}
