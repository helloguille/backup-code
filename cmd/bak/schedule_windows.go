package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const taskName = "bak"

// Task Scheduler: an hourly task for the current user. Its output goes to
// %LOCALAPPDATA%\bak\bak.log through cmd, which can redirect.
func installSchedule(bin string) (string, error) {
	logDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "bak")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	log := filepath.Join(logDir, "bak.log")
	run := fmt.Sprintf(`cmd /c ""%s" backup --due >> "%s" 2>&1"`, bin, log)
	out, err := exec.Command("schtasks", "/Create", "/F", "/SC", "HOURLY", "/TN", taskName, "/TR", run).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("schtasks: %v: %s", err, out)
	}
	return fmt.Sprintf("installed scheduled task %q (hourly)\nlog: %s", taskName, log), nil
}

func uninstallSchedule() error {
	out, err := exec.Command("schtasks", "/Delete", "/F", "/TN", taskName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, out)
	}
	return nil
}
