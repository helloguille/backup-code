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
		Short: "Back up automatically: an hourly job",
		Long: `The job runs "backup-code backup --due" every hour with the system's own
scheduler: launchd on macOS, a systemd user timer on Linux, Task Scheduler on
Windows. Each set runs to each storage when its schedule says so; what was
missed (asleep, disk unplugged) runs at the next check.`,
		Example: `backup-code schedule install
backup-code schedule uninstall`,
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
