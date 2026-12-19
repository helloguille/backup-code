package sched

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/helloguille/backup-code/internal/cfg"
)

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

func Install(bin string) (string, error) {
	home, _ := os.UserHomeDir()
	p := Plist()
	body := strings.NewReplacer("{{label}}", Label, "{{bin}}", html.EscapeString(bin),
		"{{log}}", html.EscapeString(filepath.Join(home, "Library", "Logs", cfg.Name+".log"))).Replace(plist)
	_ = exec.Command("launchctl", "unload", p).Run()
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		return "", err
	}
	if out, err := exec.Command("launchctl", "load", "-w", p).CombinedOutput(); err != nil {
		return "", fmt.Errorf("launchctl: %v: %s", err, out)
	}
	return fmt.Sprintf("installed %s\nchecks hourly; log: ~/Library/Logs/%s.log", p, cfg.Name), nil
}

func Uninstall() error { return unload(Plist()) }

func unload(p string) error {
	_ = exec.Command("launchctl", "unload", "-w", p).Run()
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
