package bak

import (
	"testing"
	"time"
)

func TestApplyPolicy(t *testing.T) {
	var snaps Snapshots
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	for d := 0; d < 60; d++ { // one snapshot a day for 60 days
		snaps = append(snaps, &Snapshot{Time: start.AddDate(0, 0, d)})
	}
	keep, remove := ApplyPolicy(snaps, ExpirePolicy{Daily: 7, Monthly: 3})
	// Days run Jan 1 – Mar 1. Dailies keep Feb 24 – Mar 1, which already hold
	// the newest of March and February; monthly adds only Jan 31: 8 in all.
	if len(keep) != 8 || len(keep)+len(remove) != 60 {
		t.Fatalf("kept %d, removed %d", len(keep), len(remove))
	}
	if !keep[0].Time.Equal(start.AddDate(0, 0, 59)) {
		t.Error("newest snapshot must be kept first")
	}
	keep, _ = ApplyPolicy(snaps, ExpirePolicy{Last: 3})
	if len(keep) != 3 {
		t.Errorf("last 3: kept %d", len(keep))
	}
	keep, remove = ApplyPolicy(snaps, ExpirePolicy{})
	if len(keep) != 60 || len(remove) != 0 {
		t.Error("empty policy must keep everything")
	}
}
