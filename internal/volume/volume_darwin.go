package volume

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"howett.net/plist"
)

// Inspect asks diskutil about the volume mounted at path.
func Inspect(path string) (Info, error) {
	out, err := exec.Command("diskutil", "info", "-plist", path).Output()
	if err != nil {
		return Info{}, fmt.Errorf("%s is not a mounted volume", path)
	}
	var d struct {
		VolumeName                     string
		VolumeUUID                     string
		MountPoint                     string
		FilesystemType                 string
		TotalSize                      int64
		Internal                       bool
		RemovableMediaOrExternalDevice bool
		WritableVolume                 bool
		APFSVolumeRoles                []string
		BusProtocol                    string
	}
	if _, err := plist.Unmarshal(out, &d); err != nil {
		return Info{}, fmt.Errorf("diskutil: %w", err)
	}
	if d.VolumeUUID == "" || d.MountPoint == "" {
		return Info{}, fmt.Errorf("%s is not a mounted volume", path)
	}
	in := Info{Name: d.VolumeName, UUID: d.VolumeUUID, Mount: d.MountPoint, FS: d.FilesystemType,
		Size: d.TotalSize, External: !d.Internal || d.RemovableMediaOrExternalDevice, Writable: d.WritableVolume,
		Installer: d.BusProtocol == "Disk Image" && !d.WritableVolume}
	for _, r := range d.APFSVolumeRoles {
		in.TimeMachine = in.TimeMachine || r == "Backup"
	}
	for _, marker := range []string{"Backups.backupdb", ".com.apple.timemachine.supported"} {
		if _, err := os.Stat(filepath.Join(in.Mount, marker)); err == nil {
			in.TimeMachine = true
		}
	}
	var st syscall.Statfs_t
	if syscall.Statfs(in.Mount, &st) == nil {
		in.Free = int64(st.Bavail) * int64(st.Bsize)
	}
	return in, nil
}
func scan() []Info {
	var list []Info
	for _, mnt := range mountPoints() {
		if in, err := Inspect(mnt); err == nil && !in.Installer {
			list = append(list, in)
		}
	}
	return list
}

// mountPoints asks the kernel for every mounted local filesystem, so a disk
// is found wherever it is mounted, not only under /Volumes.
func mountPoints() []string {
	n, err := syscall.Getfsstat(nil, 1 /* MNT_WAIT */)
	if err != nil || n == 0 {
		return nil
	}
	buf := make([]syscall.Statfs_t, n)
	if n, err = syscall.Getfsstat(buf, 1); err != nil {
		return nil
	}
	var out []string
	for _, st := range buf[:n] {
		mnt := cstr(st.Mntonname[:])
		fs := cstr(st.Fstypename[:])
		if fs == "devfs" || fs == "autofs" || mnt == "/" || strings.HasPrefix(mnt, "/System/") ||
			strings.Contains(mnt, "com.apple.TimeMachine") || st.Flags&0x1000 == 0 /* MNT_LOCAL */ {
			continue
		}
		out = append(out, mnt)
	}
	return out
}

func cstr(b []int8) string {
	s := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		s = append(s, byte(c))
	}
	return string(s)
}
