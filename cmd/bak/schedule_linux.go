package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// A systemd user timer: runs while the user is logged in (or always, with
// "loginctl enable-linger"), and Persistent catches up after sleep.
const unitService = `[Unit]
Description=bak: run due backups

[Service]
Type=oneshot
ExecStart=%q backup --due
Nice=10
IOSchedulingClass=idle
`

const unitTimer = `[Unit]
Description=bak: check hourly for due backups

[Timer]
OnBootSec=5min
OnUnitActiveSec=1h
Persistent=true

[Install]
WantedBy=timers.target
`

func unitDir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "systemd", "user")
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %v: %v: %s", args, err, out)
	}
	return nil
}

func installSchedule(bin string) (string, error) {
	dir := unitDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "bak.service"), []byte(fmt.Sprintf(unitService, bin)), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "bak.timer"), []byte(unitTimer), 0o644); err != nil {
		return "", err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return "", err
	}
	if err := systemctl("enable", "--now", "bak.timer"); err != nil {
		return "", err
	}
	return "installed systemd user timer bak.timer (hourly)\nlog: journalctl --user -u bak\n" +
		"to run while logged out too: loginctl enable-linger $USER", nil
}

func uninstallSchedule() error {
	_ = systemctl("disable", "--now", "bak.timer")
	for _, f := range []string{"bak.timer", "bak.service"} {
		if err := os.Remove(filepath.Join(unitDir(), f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return systemctl("daemon-reload")
}
