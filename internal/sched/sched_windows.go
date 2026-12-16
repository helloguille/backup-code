package sched

import (
	"os/exec"

	"github.com/helloguille/backup-code/internal/cfg"
)

// TaskName of the Task Scheduler task `backup-code schedule install` creates.
const (
	TaskName       = cfg.Name
	legacyTaskName = "bak"
)

func legacyInstalled() bool {
	return exec.Command("schtasks", "/Query", "/TN", legacyTaskName).Run() == nil
}

func uninstallLegacy() error { return deleteTask(legacyTaskName) }

func query() Status {
	s := Status{Where: `Task Scheduler task "` + TaskName + `"`}
	if exec.Command("schtasks", "/Query", "/TN", TaskName).Run() == nil {
		s.Installed, s.Loaded = true, true
	}
	return s
}

func installedFile() string { return "" }
