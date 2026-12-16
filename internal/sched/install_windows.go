package sched

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/cfg"
)

// Task Scheduler: an hourly task for the current user. Its output goes to
// %LOCALAPPDATA%\backup-code\backup-code.log through cmd, which can redirect.
func Install(bin string) (string, error) {
	logDir := filepath.Join(os.Getenv("LOCALAPPDATA"), cfg.Name)
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	log := filepath.Join(logDir, cfg.Name+".log")
	run := fmt.Sprintf(`cmd /c ""%s" backup --due >> "%s" 2>&1"`, bin, log)
	out, err := exec.Command("schtasks", "/Create", "/F", "/SC", "HOURLY", "/TN", TaskName, "/TR", run).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("schtasks: %v: %s", err, out)
	}
	return fmt.Sprintf("installed scheduled task %q (hourly)\nlog: %s", TaskName, log), nil
}

func Uninstall() error { return deleteTask(TaskName) }

func deleteTask(name string) error {
	out, err := exec.Command("schtasks", "/Delete", "/F", "/TN", name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %v: %s", err, out)
	}
	return nil
}
