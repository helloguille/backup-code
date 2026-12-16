package sched

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/cfg"
)

// Label of the launchd agent `backup-code schedule install` writes; the
// one before the rename is moved by MoveLegacy.
const (
	Label       = "com.helloguille." + cfg.Name
	legacyLabel = "com.helloguille.bak"
)

func Plist() string { return plistOf(Label) }

func plistOf(label string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func legacyInstalled() bool {
	_, err := os.Stat(plistOf(legacyLabel))
	return err == nil
}

func uninstallLegacy() error { return unload(plistOf(legacyLabel)) }

func query() Status {
	s := Status{Where: "launchd agent " + Label}
	if _, err := os.Stat(Plist()); err == nil {
		s.Installed = true
		s.Loaded = exec.Command("launchctl", "list", Label).Run() == nil
	}
	return s
}

func installedFile() string { return Plist() }
