package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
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

func init() {
	schedule := &cobra.Command{
		Use:   "schedule",
		Short: "Run due backups automatically (macOS launchd agent, hourly check)",
		Long: `Installs a launchd agent that runs "bak backup --due" every hour and at login.
Each set → storage pair runs when its schedule says so; missed runs (the Mac
was asleep or a disk was not connected) run at the next check.

Log: ~/Library/Logs/bak.log`,
	}
	install := &cobra.Command{
		Use:   "install",
		Short: "Install and start the agent",
		RunE: func(*cobra.Command, []string) error {
			bin, err := os.Executable()
			if err != nil {
				return err
			}
			bin, _ = filepath.EvalSymlinks(bin)
			home, _ := os.UserHomeDir()
			p := filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")
			body := strings.NewReplacer("{{label}}", agentLabel, "{{bin}}", bin,
				"{{log}}", filepath.Join(home, "Library", "Logs", "bak.log")).Replace(plist)
			_ = exec.Command("launchctl", "unload", p).Run()
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				return err
			}
			if out, err := exec.Command("launchctl", "load", "-w", p).CombinedOutput(); err != nil {
				return fmt.Errorf("launchctl: %v: %s", err, out)
			}
			fmt.Printf("installed %s\nchecks hourly; log: ~/Library/Logs/bak.log\n", p)
			return nil
		},
	}
	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and remove the agent",
		RunE: func(*cobra.Command, []string) error {
			home, _ := os.UserHomeDir()
			p := filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")
			_ = exec.Command("launchctl", "unload", "-w", p).Run()
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
			fmt.Println("removed")
			return nil
		},
	}
	schedule.AddCommand(install, uninstall)
	root.AddCommand(schedule)
}
