package cfg

import (
	"strings"
	"testing"
)

func TestUpgradeFoldsVolumesIntoStorages(t *testing.T) {
	c, err := Parse([]byte(`{
  "volumes": {
    "RED":     { "uuid": "U-RED", "label": "RED", "note": "the red SSD" },
    "Archive": { "uuid": "U-ARC", "label": "Archive", "backup_media": true, "note": "photos" },
    "Spare":   { "uuid": "U-SPARE", "label": "Spare" }
  },
  "storages": { "RED": { "type": "local", "volume": "RED", "path": "backup-code" },
                "Old": { "type": "local", "volume": "RED" } },
  "sets": { "docs": { "include": ["~/Documents"], "targets": { "RED": { "schedule": "daily" } } } }
}`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Upgraded() || c.Volumes != nil {
		t.Fatal("not upgraded")
	}
	red := c.Storages["RED"]
	if red.Type != "disk" || red.UUID != "U-RED" || red.Note != "the red SSD" || red.Path != "backup-code" || red.Volume != "" {
		t.Errorf("RED = %+v", red)
	}
	if old := c.Storages["Old"]; old.Type != "disk" || old.Path != LegacyFolder {
		t.Errorf("an empty path was the old folder: %+v", old)
	}
	if a := c.SkipDisks["Archive"]; a == nil || a.UUID != "U-ARC" || a.Note != "photos" {
		t.Errorf("Archive = %+v", a)
	}
	if s := c.Storages["Spare"]; s == nil || s.Type != "disk" || s.UUID != "U-SPARE" {
		t.Errorf("a disk without a storage becomes one: %+v", s)
	}
	if got := c.StoragesOn("u-red"); len(got) != 2 {
		t.Errorf("StoragesOn = %v", got)
	}
	again, err := Parse(must(c.Marshal()))
	if err != nil || again.Upgraded() {
		t.Fatalf("the saved form reads as current: %v", err)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// Encryption is a storage's: the old per-set key is dropped on load, and a
// set that requires encryption does not validate on an unencrypted storage.
func TestEncryptionIsAStorages(t *testing.T) {
	c, err := Parse([]byte(`{"storages": {"RED": {"type": "local", "path": "/x", "encrypted": false}},
		"sets": {"photos": {"include": ["~/Pictures"], "encryption": "none",
		"targets": {"RED": {"schedule": "daily"}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Sets["photos"].Encryption != "" || !c.Upgraded() {
		t.Fatal("the per-set encryption was kept")
	}
	if !c.Storages["RED"].Open() {
		t.Fatal(`"encrypted": false is not open`)
	}
	_, err = Parse([]byte(`{"storages": {"RED": {"type": "local", "path": "/x", "encrypted": false}},
		"sets": {"keys": {"include": ["~/.ssh"], "requires_encrypted": true,
		"targets": {"RED": {"schedule": "daily"}}}}}`))
	if err == nil || !strings.Contains(err.Error(), "requires encryption") {
		t.Fatalf("a set that requires encryption validated on an unencrypted storage: %v", err)
	}
}
