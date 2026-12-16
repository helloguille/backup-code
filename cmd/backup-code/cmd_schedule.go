package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/sched"
)

func init() {
	schedule := &cobra.Command{
		Use:   "schedule",
		Short: "Run due backups automatically (hourly check)",
		Long: `Installs a job that runs "backup-code backup --due" every hour, using the system's
own scheduler: a launchd agent on macOS, a systemd user timer on Linux, Task
Scheduler on Windows. Each set → storage pair runs when its schedule says
so; missed runs (the computer was asleep, a disk was not connected) run at
the next check.`,
	}
	install := &cobra.Command{
		Use:   "install",
		Short: "Install and start the hourly job",
		RunE: func(*cobra.Command, []string) error {
			bin, err := os.Executable()
			if err != nil {
				return err
			}
			bin, _ = filepath.EvalSymlinks(bin)
			msg, err := sched.Install(bin)
			if err != nil {
				return err
			}
			fmt.Println(msg)
			return nil
		},
	}
	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and remove the hourly job",
		RunE: func(*cobra.Command, []string) error {
			if err := sched.Uninstall(); err != nil {
				return err
			}
			fmt.Println("removed")
			return nil
		},
	}
	schedule.AddCommand(install, uninstall)
	root.AddCommand(schedule)
}
