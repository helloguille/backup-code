// Package volume identifies disks by their UUID, the way Docker names its
// volumes: a disk is registered once under a name and found again wherever
// macOS mounts it, and a different disk with the same label is never mistaken
// for it.
package volume

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"howett.net/plist"
)

// Info describes a mounted volume.
type Info struct {
	Name        string `json:"name"`  // label shown in Finder
	UUID        string `json:"uuid"`  // VolumeUUID, stable across mounts
	Mount       string `json:"mount"` // current mount point
	FS          string `json:"fs"`
	Size        int64  `json:"size"`
	Free        int64  `json:"free"`
	External    bool   `json:"external"`
	Writable    bool   `json:"writable"`
	TimeMachine bool   `json:"time_machine,omitempty"` // a Time Machine destination
}

// ErrNotConnected means a registered disk is not mounted right now.
var ErrNotConnected = errors.New("disk not connected")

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
	}
	if _, err := plist.Unmarshal(out, &d); err != nil {
		return Info{}, fmt.Errorf("diskutil: %w", err)
	}
	if d.VolumeUUID == "" || d.MountPoint == "" {
		return Info{}, fmt.Errorf("%s is not a mounted volume", path)
	}
	in := Info{Name: d.VolumeName, UUID: d.VolumeUUID, Mount: d.MountPoint, FS: d.FilesystemType,
		Size: d.TotalSize, External: !d.Internal || d.RemovableMediaOrExternalDevice, Writable: d.WritableVolume}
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

var cache struct {
	sync.Mutex
	at   time.Time
	list []Info
}

// Mounted lists the volumes under /Volumes (cached for a few seconds, since
// the dashboard asks on every refresh).
func Mounted() []Info {
	cache.Lock()
	defer cache.Unlock()
	if time.Since(cache.at) < 5*time.Second {
		return cache.list
	}
	var list []Info
	for _, mnt := range mountPoints() {
		if in, err := Inspect(mnt); err == nil {
			list = append(list, in)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	cache.list, cache.at = list, time.Now()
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

// Forget drops the cache, e.g. right after a disk was plugged in.
func Forget() {
	cache.Lock()
	cache.at = time.Time{}
	cache.Unlock()
}

// Find returns where the volume with uuid is mounted.
func Find(uuid string) (Info, bool) {
	for _, in := range Mounted() {
		if strings.EqualFold(in.UUID, uuid) {
			return in, true
		}
	}
	return Info{}, false
}
