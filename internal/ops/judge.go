package ops

import (
	"fmt"
	"time"

	"github.com/helloguille/backup-code/internal/cfg"
)

// State is what a set → storage pair needs, in the words the dashboard
// shows on its badge and the assistant repeats.
type State string

const (
	StateMigrate State = "MIGRATE"   // the storage's encryption changed: its snapshots must move first
	StateFailed  State = "FAILED"    // the last backup failed
	StateOffline State = "OFFLINE"   // the storage cannot be reached now
	StateSetup   State = "SETUP"     // the storage needs backup-code init
	StateNever   State = "NEVER RUN" // no backup yet
	StateWarn    State = "WARN"      // the last backup could not read some files
	StateDue     State = "DUE"       // its schedule says now
	StateOK      State = "OK"
)

// NeedsLook reports a state the user has to act on.
func (s State) NeedsLook() bool {
	return s == StateMigrate || s == StateFailed || s == StateSetup || s == StateWarn
}

// CanBackUp reports whether a backup could start now.
func (s State) CanBackUp() bool {
	return s != StateMigrate && s != StateOffline && s != StateSetup
}

// Judge gives a pair's state and why, most pressing first: a pair that
// must migrate or that failed says so even while its disk is unplugged.
func Judge(c *cfg.Config, run *cfg.RunState, p cfg.Pair, now time.Time) (State, string) {
	if run == nil {
		run = &cfg.RunState{}
	}
	if NeedsMigration(c, p.Storage, run) {
		return StateMigrate, "storage " + p.Storage + " is " + kindWord(c.Storages[p.Storage].Open()) + " now: the snapshots are still in the " +
			kindWord(!c.Storages[p.Storage].Open()) + " repository; backups wait until they move"
	}
	if run.LastError != "" && run.LastErrorAt.After(run.LastSuccess) {
		return StateFailed, run.LastError
	}
	if ok, why := Available(c, p.Storage); !ok {
		return StateOffline, why
	}
	if !Initialised(c, p.Storage) {
		how := cfg.Name + " init " + p.Storage
		if c.Storages[p.Storage].OnDisk() {
			how += ", or i in Disks"
		}
		if c.Storages[p.Storage].Encrypted != nil {
			return StateSetup, "its password is not in this computer's keyring: " + cfg.Name + " init " + p.Storage
		}
		return StateSetup, "not set up: " + how
	}
	if run.LastSuccess.IsZero() {
		return StateNever, ""
	}
	if run.Warnings > 0 {
		return StateWarn, fmt.Sprintf("%d files could not be read", run.Warnings)
	}
	if sch, err := cfg.ParseSchedule(p.Target.Schedule); err == nil && !sch.Manual() && !now.Before(sch.Next(run.LastSuccess)) {
		return StateDue, ""
	}
	return StateOK, ""
}
