package sched

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Task Scheduler: an hourly task for the current user. Its output goes to
// %LOCALAPPDATA%\bak\bak.log through cmd, which can redirect.
func Install(bin string) (string, error) {
	logDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "bak")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	log := filepath.Join(logDir, "bak.log")
	run := fmt.Sprintf(`cmd /c ""%s" backup --due >> "%s" 2>&1"`, bin, log)
	out, err := exec.Command("schtasks", "/Create", "/F", "/SC", "HOURLY", "/TN", TaskName, "/TR", run).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("schtasks: %v: %s", err, out)
	}
	return fmt.Sprintf("installed scheduled task %q (hourly)\nlog: %s", TaskName, log), nil
}

func Uninstall() error {
	out, err := exec.Command("schtasks", "/Delete", "/F", "/TN", TaskName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, out)
	}
	return nil
}
