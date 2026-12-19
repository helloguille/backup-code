// Package volume identifies disks by their UUID, the way Docker names its
// volumes: a disk is registered once under a name and found again wherever
// the system mounts it (macOS, Linux or Windows), and a different disk with the same label is never mistaken
// for it.
package volume

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Info describes a mounted volume.
type Info struct {
	Name        string `json:"name"`  // the disk's label
	UUID        string `json:"uuid"`  // stable across mounts: volume UUID, or the volume GUID on Windows
	Mount       string `json:"mount"` // current mount point
	FS          string `json:"fs"`
	Size        int64  `json:"size"`
	Free        int64  `json:"free"`
	External    bool   `json:"external"`
	Writable    bool   `json:"writable"`
	TimeMachine bool   `json:"time_machine,omitempty"` // a Time Machine destination
	// Installer: a read-only disk image, such as an app's .dmg. It cannot
	// hold backups, so the disk list leaves it out.
	Installer bool `json:"-"`
}

var cache struct {
	sync.Mutex
	at   time.Time
	list []Info
}

// ErrNotConnected means a registered disk is not mounted right now.
var ErrNotConnected = errors.New("not plugged in")

// Mounted lists the volumes under /Volumes (cached for a few seconds, since
// the dashboard asks on every refresh).
func Mounted() []Info {
	cache.Lock()
	defer cache.Unlock()
	if time.Since(cache.at) < 5*time.Second {
		return cache.list
	}
	list := scan()
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	cache.list, cache.at = list, time.Now()
	return list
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
