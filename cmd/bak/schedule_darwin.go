package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const agentLabel = "com.helloguille.bak"

var plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>{{label}}</string>
  <key>ProgramArguments</key>
  <array><string>{{bin}}</string><string>backup</string><string>--due</string></array>
  <key>StartInterval</key><integer>3600</integer>
  <key>RunAtLoad</key><true/>
  <key>LowPriorityIO</key><true/>
  <key>ProcessType</key><string>Background</string>
  <key>StandardOutPath</key><string>{{log}}</string>
  <key>StandardErrorPath</key><string>{{log}}</string>
</dict>
</plist>
`

func launchAgent() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")
}

func installSchedule(bin string) (string, error) {
	home, _ := os.UserHomeDir()
	p := launchAgent()
	body := strings.NewReplacer("{{label}}", agentLabel, "{{bin}}", bin,
		"{{log}}", filepath.Join(home, "Library", "Logs", "bak.log")).Replace(plist)
	_ = exec.Command("launchctl", "unload", p).Run()
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		return "", err
	}
	if out, err := exec.Command("launchctl", "load", "-w", p).CombinedOutput(); err != nil {
		return "", fmt.Errorf("launchctl: %v: %s", err, out)
	}
	return fmt.Sprintf("installed %s\nchecks hourly; log: ~/Library/Logs/bak.log", p), nil
}

func uninstallSchedule() error {
	p := launchAgent()
	_ = exec.Command("launchctl", "unload", "-w", p).Run()
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
