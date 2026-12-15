package sched

import (
	"testing"
	"time"
)

func TestExpected(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02 15:04", s); return v }
	s := Status{Installed: true, Loaded: true, LastCheck: at("2026-12-15 01:46")}
	now := at("2026-12-15 02:00")
	for _, c := range []struct{ due, want string }{
		{"2026-12-16 00:44", "2026-12-16 00:46"}, // first check after due
		{"2026-12-16 00:46", "2026-12-16 00:46"}, // a check right at due
		{"2026-12-14 00:00", "2026-12-15 02:46"}, // overdue: the next check
	} {
		got, ok := s.Expected(at(c.due), now)
		if !ok || !got.Equal(at(c.want)) {
			t.Errorf("due %s: got %v, want %s", c.due, got, c.want)
		}
	}
	if _, ok := (Status{}).Expected(now, now); ok {
		t.Error("not installed must not expect a run")
	}
}
