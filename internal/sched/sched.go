// Package sched tells whether backup-code's hourly job (the part that runs backups
// when the dashboard is closed) is installed, and when it last ran.
package sched

import (
	"os"
	"path/filepath"
	"time"

	"github.com/helloguille/backup-code/internal/cfg"
)

// Status of the hourly job.
type Status struct {
	Installed bool      `json:"installed"`
	Loaded    bool      `json:"loaded"`               // the system scheduler has it active
	Where     string    `json:"where,omitempty"`      // what is installed: a launchd agent, a systemd timer, a task
	LastCheck time.Time `json:"last_check,omitempty"` // when `backup-code backup --due` last ran
	since     time.Time // when it was installed: the hourly rhythm starts there
}

// Running: installed, active and seen within the last two hours. A job that
// is installed but has not run for longer is stuck or the computer slept.
func (s Status) Running(now time.Time) bool {
	return s.Installed && s.Loaded && !s.LastCheck.IsZero() && now.Sub(s.LastCheck) < 2*time.Hour
}

func heartbeat() string { return filepath.Join(cfg.StateDir(), "last-check") }

// Beat records that the hourly job ran.
func Beat() {
	_ = os.MkdirAll(cfg.StateDir(), 0o700)
	_ = os.WriteFile(heartbeat(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o600)
}

// Get reads the scheduler and the last heartbeat.
func Get() Status {
	s := query()
	if fi, err := os.Stat(heartbeat()); err == nil {
		s.LastCheck = fi.ModTime()
	}
	if fi, err := os.Stat(installedFile()); err == nil {
		s.since = fi.ModTime()
	}
	return s
}

// Expected is when a backup due at due will actually start: the first
// hourly check at or after it. Every scheduler backup-code installs runs the check
// an hour after the previous one. ok is false when nothing runs on its own.
func (s Status) Expected(due, now time.Time) (time.Time, bool) {
	if !s.Installed || !s.Loaded {
		return time.Time{}, false
	}
	from := due
	if now.After(due) {
		from = now
	}
	anchor := s.LastCheck
	if anchor.IsZero() {
		anchor = s.since
	}
	if anchor.IsZero() || anchor.After(from) {
		return from.Add(time.Hour), true // within the hour
	}
	n := from.Sub(anchor) / time.Hour
	at := anchor.Add(n * time.Hour)
	if at.Before(from) {
		at = at.Add(time.Hour)
	}
	return at, true
}

// MoveLegacy replaces the hourly job installed under the old name (bak)
// with one under the new name that runs bin.
func MoveLegacy(bin string) error {
	if !legacyInstalled() {
		return nil
	}
	if err := uninstallLegacy(); err != nil {
		return err
	}
	_, err := Install(bin)
	return err
}
