package sched

import (
	"os"
	"os/exec"
	"path/filepath"
)

// Label of the launchd agent `bak schedule install` writes.
const Label = "com.helloguille.bak"

func Plist() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
}

func query() Status {
	s := Status{Where: "launchd agent " + Label}
	if _, err := os.Stat(Plist()); err == nil {
		s.Installed = true
		s.Loaded = exec.Command("launchctl", "list", Label).Run() == nil
	}
	return s
}

func installedFile() string { return Plist() }
