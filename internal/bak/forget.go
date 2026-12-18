package bak

import (
	"fmt"
	"time"
)

// ExpirePolicy says which snapshots of a set to keep (restic's forget policy).
// A zero policy keeps everything.
type ExpirePolicy struct {
	Last, Hourly, Daily, Weekly, Monthly, Yearly int
}

func (p ExpirePolicy) Empty() bool { return p == ExpirePolicy{} }

type bucket struct {
	count int
	key   func(time.Time) string
	last  string
}

// ApplyPolicy splits snapshots (one set) into those to keep and to remove.
// Each rule keeps the newest snapshot of each of its last N periods. The two
// most recent snapshots are always kept, so the latest backup can be
// compared with the one before it (a weekly rule alone would keep only the
// newest of the week); deduplication makes the extra one nearly free.
func ApplyPolicy(list Snapshots, p ExpirePolicy) (keep, remove Snapshots) {
	list = append(Snapshots(nil), list...)
	list.SortNewestFirst()
	if p.Empty() {
		return list, nil
	}
	buckets := []*bucket{
		{p.Last, func(t time.Time) string { return t.Format(time.RFC3339Nano) }, ""},
		{p.Hourly, func(t time.Time) string { return t.Format("2006-01-02 15") }, ""},
		{p.Daily, func(t time.Time) string { return t.Format("2006-01-02") }, ""},
		{p.Weekly, func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprintf("%d-%02d", y, w) }, ""},
		{p.Monthly, func(t time.Time) string { return t.Format("2006-01") }, ""},
		{p.Yearly, func(t time.Time) string { return t.Format("2006") }, ""},
	}
	for i, sn := range list {
		t := sn.Time.Local()
		kept := i < 2
		for _, b := range buckets {
			if b.count <= 0 {
				continue
			}
			if k := b.key(t); k != b.last {
				b.last = k
				b.count--
				kept = true
			}
		}
		if kept {
			keep = append(keep, sn)
		} else {
			remove = append(remove, sn)
		}
	}
	return keep, remove
}
