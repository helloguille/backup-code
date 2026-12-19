package sched

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/helloguille/backup-code/internal/cfg"
)

// A systemd user timer: runs while the user is logged in (or always, with
// "loginctl enable-linger"), and Persistent catches up after sleep.
const unitService = `[Unit]
Description=backup-code: run due backups

[Service]
Type=oneshot
ExecStart=%s backup --due
Nice=10
IOSchedulingClass=idle
`

const unitTimer = `[Unit]
Description=backup-code: check hourly for due backups

[Timer]
OnBootSec=5min
OnUnitActiveSec=1h
Persistent=true

[Install]
WantedBy=timers.target
`

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %v: %v: %s", args, err, out)
	}
	return nil
}

func Install(bin string) (string, error) {
	dir := UnitDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// in a unit file % starts a specifier and $ a variable: doubled, they are themselves
	exe := strings.NewReplacer("%", "%%", "$", "$$").Replace(fmt.Sprintf("%q", bin))
	if err := os.WriteFile(filepath.Join(dir, cfg.Name+".service"), []byte(fmt.Sprintf(unitService, exe)), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, cfg.Name+".timer"), []byte(unitTimer), 0o644); err != nil {
		return "", err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return "", err
	}
	if err := systemctl("enable", "--now", cfg.Name+".timer"); err != nil {
		return "", err
	}
	return "installed systemd user timer " + cfg.Name + ".timer (hourly)\nlog: journalctl --user -u " + cfg.Name + "\n" +
		"to run while logged out too: loginctl enable-linger $USER", nil
}

func Uninstall() error { return uninstallUnits(cfg.Name) }

func uninstallLegacy() error { return uninstallUnits("bak") }

func legacyInstalled() bool {
	_, err := os.Stat(filepath.Join(UnitDir(), "bak.timer"))
	return err == nil
}

func uninstallUnits(name string) error {
	_ = systemctl("disable", "--now", name+".timer")
	for _, f := range []string{name + ".timer", name + ".service"} {
		if err := os.Remove(filepath.Join(UnitDir(), f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return systemctl("daemon-reload")
}
