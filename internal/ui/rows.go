// Package ui is the terminal dashboard (Bubble Tea).
package ui

import (
	"fmt"
	"time"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// Row is one set → storage line of the status table.
type Row struct {
	Set, Storage                 string
	Schedule, LastOK, Next, Size string
	State                        ops.State // the badge
	Why                          string    // what the badge means, when it needs saying
	Pair                         cfg.Pair
	Run                          *cfg.RunState
}

// Rows builds the status table.
func Rows(c *cfg.Config, st *cfg.State, now time.Time) []Row {
	var out []Row
	for _, p := range c.Pairs() {
		sch, _ := cfg.ParseSchedule(p.Target.Schedule)
		r := Row{Set: p.Set, Storage: p.Storage, Schedule: sch.Name, Pair: p, Run: st.Runs[p.Key()], LastOK: "never"}
		r.State, r.Why = ops.Judge(c, r.Run, p, now)
		var last time.Time
		if run := r.Run; run != nil && !run.LastSuccess.IsZero() {
			last = run.LastSuccess
			r.LastOK, r.Size = Ago(now, last), ops.HumanBytes(run.Bytes)
		}
		switch r.State {
		case ops.StateFailed:
			r.Why = Ago(now, r.Run.LastErrorAt) + ": " + r.Why
		case ops.StateMigrate:
			r.Why += ". Press M to move them"
		}
		switch next := sch.Next(last); {
		case sch.Manual():
			r.Next = "manual"
		case !now.Before(next):
			r.Next = "due now"
		default:
			r.Next = "in " + Until(now, next)
		}
		out = append(out, r)
	}
	return out
}

// Ago formats a past time compactly.
func Ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// Until formats a future duration compactly.
func Until(now, t time.Time) string {
	d := t.Sub(now)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes())+1)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
