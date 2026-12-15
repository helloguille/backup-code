// Package ui is the terminal dashboard (Bubble Tea).
package ui

import (
	"fmt"
	"time"

	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ops"
)

// Row is one set → storage line of the status table.
type Row struct {
	Set, Storage                 string
	Schedule, LastOK, Next, Size string
	Status                       string
	Health                       health
	Pair                         cfg.Pair
	Run                          *cfg.RunState
}

type health int

const (
	healthOK health = iota
	healthDue
	healthWarn
	healthFail
	healthNever
)

// Rows builds the status table.
func Rows(c *cfg.Config, st *cfg.State, now time.Time) []Row {
	var out []Row
	for _, p := range c.Pairs() {
		sch, _ := cfg.ParseSchedule(p.Target.Schedule)
		r := Row{Set: p.Set, Storage: p.Storage, Schedule: sch.Name, Pair: p, Run: st.Runs[p.Key()]}
		run := r.Run
		if run == nil {
			run = &cfg.RunState{}
		}
		switch {
		case run.LastSuccess.IsZero():
			r.LastOK, r.Health, r.Status = "never", healthNever, "not run yet"
		default:
			r.LastOK = Ago(now, run.LastSuccess)
			r.Size = ops.HumanBytes(run.Bytes)
			r.Status = fmt.Sprintf("ok | %d files | +%s", run.Files, ops.HumanBytes(run.NewBytes))
			if run.Warnings > 0 {
				r.Status += fmt.Sprintf(" | %d warnings", run.Warnings)
				r.Health = healthWarn
			}
		}
		if ok, why := ops.Available(c, p.Storage); !ok && r.Health != healthFail {
			r.Status = why
			if r.Health == healthOK || r.Health == healthDue {
				r.Health = healthNever
			}
		}
		if !ops.Initialised(c, p.Set, p.Storage) {
			r.Status, r.Health = "not initialised: bak init "+p.Storage, healthFail
			if ok, why := ops.Available(c, p.Storage); !ok {
				r.Status = why // init cannot help until the storage is there
			}
		}
		if run.LastError != "" && run.LastErrorAt.After(run.LastSuccess) {
			r.Status, r.Health = "FAILED "+Ago(now, run.LastErrorAt)+": "+run.LastError, healthFail
		}
		if ops.NeedsMigration(c, p.Set, r.Run) {
			to := "unencrypted"
			if !c.Sets[p.Set].Open() {
				to = "encrypted"
			}
			r.Status, r.Health = "MIGRATE now "+to+": its snapshots are still in the other repository; backups wait. Press M to move them", healthFail
		}
		switch next := sch.Next(run.LastSuccess); {
		case sch.Manual():
			r.Next = "manual"
		case !now.Before(next):
			r.Next = "due now"
			if r.Health == healthOK {
				r.Health = healthDue
			}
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
