package sched

import "os/exec"

// TaskName of the Task Scheduler task `bak schedule install` creates.
const TaskName = "bak"

func query() Status {
	s := Status{Where: `Task Scheduler task "bak"`}
	if exec.Command("schtasks", "/Query", "/TN", TaskName).Run() == nil {
		s.Installed, s.Loaded = true, true
	}
	return s
}

func installedFile() string { return "" }
