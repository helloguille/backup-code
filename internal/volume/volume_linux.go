package volume

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// On Linux, lsblk knows every block device: its filesystem UUID, label,
// mount point, and whether it is removable or hot-pluggable (USB).
type blockDev struct {
	UUID        string          `json:"uuid"`
	Label       string          `json:"label"`
	FSType      string          `json:"fstype"`
	Mountpoint  string          `json:"mountpoint"`
	Mountpoints []string        `json:"mountpoints"` // newer lsblk
	Size        json.RawMessage `json:"size"`        // number or string, by version
	RM          json.RawMessage `json:"rm"`
	Hotplug     json.RawMessage `json:"hotplug"`
	RO          json.RawMessage `json:"ro"`
	Tran        string          `json:"tran"`
	Children    []blockDev      `json:"children"`
}

func truthy(r json.RawMessage) bool {
	s := strings.Trim(string(r), `"`)
	return s == "true" || s == "1"
}

func number(r json.RawMessage) int64 {
	n, _ := strconv.ParseInt(strings.Trim(string(r), `"`), 10, 64)
	return n
}

func scan() []Info {
	out, err := exec.Command("lsblk", "-J", "-b", "-o", "UUID,LABEL,FSTYPE,MOUNTPOINT,MOUNTPOINTS,SIZE,RM,HOTPLUG,RO,TRAN").Output()
	if err != nil { // older lsblk has no MOUNTPOINTS column
		out, err = exec.Command("lsblk", "-J", "-b", "-o", "UUID,LABEL,FSTYPE,MOUNTPOINT,SIZE,RM,HOTPLUG,RO,TRAN").Output()
		if err != nil {
			return nil
		}
	}
	var doc struct {
		Blockdevices []blockDev `json:"blockdevices"`
	}
	if json.Unmarshal(out, &doc) != nil {
		return nil
	}
	var list []Info
	var walk func(d blockDev, external bool)
	walk = func(d blockDev, external bool) {
		// a partition inherits "external" from its disk
		external = external || truthy(d.RM) || truthy(d.Hotplug) || d.Tran == "usb"
		mounts := d.Mountpoints
		if d.Mountpoint != "" {
			mounts = append(mounts, d.Mountpoint)
		}
		for _, m := range mounts {
			if m == "" || m == "/" || m == "[SWAP]" || strings.HasPrefix(m, "/boot") || d.UUID == "" {
				continue
			}
			in := Info{Name: d.Label, UUID: d.UUID, Mount: m, FS: d.FSType, Size: number(d.Size),
				External: external, Writable: !truthy(d.RO)}
			if in.Name == "" {
				in.Name = filepath.Base(m)
			}
			var st syscall.Statfs_t
			if syscall.Statfs(m, &st) == nil {
				in.Free = int64(st.Bavail) * int64(st.Bsize)
			}
			list = append(list, in)
			break
		}
		for _, c := range d.Children {
			walk(c, external)
		}
	}
	for _, d := range doc.Blockdevices {
		walk(d, false)
	}
	return list
}

// Inspect describes the volume mounted at path.
func Inspect(path string) (Info, error) {
	Forget()
	path = filepath.Clean(path)
	var best Info // the deepest mount holding path
	for _, in := range Mounted() {
		if rel, err := filepath.Rel(in.Mount, path); err == nil && filepath.IsLocal(rel) && len(in.Mount) > len(best.Mount) {
			best = in
		}
	}
	if best.Mount == "" {
		return Info{}, fmt.Errorf("%s is not on a mounted volume backup-code can identify (lsblk shows none with a UUID there)", path)
	}
	return best, nil
}
