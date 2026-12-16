package sched

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/cfg"
)

func UnitDir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "systemd", "user")
}

func query() Status {
	s := Status{Where: "systemd user timer backup-code.timer"}
	if _, err := os.Stat(installedFile()); err == nil {
		s.Installed = true
		s.Loaded = exec.Command("systemctl", "--user", "is-active", "--quiet", cfg.Name+".timer").Run() == nil
	}
	return s
}

func installedFile() string { return filepath.Join(UnitDir(), cfg.Name+".timer") }
