package cfg

import "time"

// legacyVolume is how disks were registered before they became storages:
// a "volumes" entry, which a local storage named in its "volume".
type legacyVolume struct {
	UUID        string    `json:"uuid"`
	Label       string    `json:"label"`
	Size        int64     `json:"size,omitempty"`
	Added       time.Time `json:"added,omitzero"`
	BackupMedia bool      `json:"backup_media,omitempty"`
	Note        string    `json:"note,omitempty"`
}

// upgrade folds the old "volumes" into the storages: a local storage on a
// volume becomes a disk storage carrying the disk's UUID, a volume marked
// backup media becomes a skip disk, and a volume with no storage becomes a
// disk storage of its own. Names do not change.
func (c *Config) upgrade() {
	for _, set := range c.Sets {
		if set != nil && set.Encryption != "" { // encryption is a storage's now
			set.Encryption = ""
			c.upgraded = true
		}
	}
	if c.Volumes == nil && !c.anyVolumeRef() {
		return
	}
	used := map[string]bool{}
	for _, s := range c.Storages {
		if s == nil || s.Type != "local" || s.Volume == "" {
			continue
		}
		v := c.Volumes[s.Volume]
		if v == nil {
			continue
		}
		used[s.Volume] = true
		s.Type, s.UUID, s.Volume = "disk", v.UUID, ""
		s.Note, s.Size, s.Added = v.Note, v.Size, v.Added
		if s.Path == "" {
			s.Path = LegacyFolder // the default before the rename; Tidy moves it
		}
	}
	for name, v := range c.Volumes {
		switch {
		case v == nil || used[name]:
		case v.BackupMedia:
			if c.SkipDisks == nil {
				c.SkipDisks = map[string]*Disk{}
			}
			c.SkipDisks[name] = &Disk{UUID: v.UUID, Note: v.Note, Size: v.Size, Added: v.Added}
		case c.Storages[name] == nil:
			if c.Storages == nil {
				c.Storages = map[string]*Storage{}
			}
			c.Storages[name] = &Storage{Type: "disk", UUID: v.UUID, Path: LegacyFolder, Note: v.Note, Size: v.Size, Added: v.Added}
		}
	}
	c.Volumes, c.upgraded = nil, true
}

func (c *Config) anyVolumeRef() bool {
	for _, s := range c.Storages {
		if s != nil && s.Volume != "" {
			return true
		}
	}
	return false
}

// Upgraded reports whether the config was read in an older form and
// should be saved again.
func (c *Config) Upgraded() bool { return c.upgraded }

// LegacyFolder is the folder on disks under the program's old name.
const LegacyFolder = "bak"
