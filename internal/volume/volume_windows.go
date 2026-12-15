package volume

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// On Windows a volume is a drive letter; its stable identity is the volume
// GUID (\\?\Volume{…}\), which stays the same whatever letter it gets.
func scan() []Info {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	system := strings.ToUpper(strings.TrimSuffix(os.Getenv("SystemDrive"), `\`))
	var list []Info
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		in, err := inspectRoot(root, system)
		if err == nil {
			list = append(list, in)
		}
	}
	return list
}

func inspectRoot(root, system string) (Info, error) {
	r, _ := windows.UTF16PtrFromString(root)
	kind := windows.GetDriveType(r)
	if kind != windows.DRIVE_REMOVABLE && kind != windows.DRIVE_FIXED {
		return Info{}, fmt.Errorf("%s: not a local disk", root)
	}
	guid := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(r, &guid[0], uint32(len(guid))); err != nil {
		return Info{}, err
	}
	label := make([]uint16, windows.MAX_PATH+1)
	fsName := make([]uint16, windows.MAX_PATH+1)
	var serial, maxLen, flags uint32
	if err := windows.GetVolumeInformation(r, &label[0], uint32(len(label)), &serial, &maxLen, &flags, &fsName[0], uint32(len(fsName))); err != nil {
		return Info{}, err
	}
	var free, total, totalFree uint64
	_ = windows.GetDiskFreeSpaceEx(r, &free, &total, &totalFree)
	id := strings.TrimSuffix(strings.TrimPrefix(windows.UTF16ToString(guid), `\\?\Volume{`), `}\`)
	in := Info{
		Name: windows.UTF16ToString(label), UUID: strings.ToUpper(id), Mount: root,
		FS: windows.UTF16ToString(fsName), Size: int64(total), Free: int64(free),
		External: kind == windows.DRIVE_REMOVABLE || !strings.EqualFold(strings.TrimSuffix(root, `\`), system),
		Writable: flags&windows.FILE_READ_ONLY_VOLUME == 0,
	}
	if in.Name == "" {
		in.Name = strings.TrimSuffix(root, `\`)
	}
	return in, nil
}

// Inspect describes the volume holding path (a drive letter like E:\).
func Inspect(path string) (Info, error) {
	root := filepath.VolumeName(path) + `\`
	return inspectRoot(root, strings.TrimSuffix(os.Getenv("SystemDrive"), `\`))
}
