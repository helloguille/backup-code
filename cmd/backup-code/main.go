// Command backup-code backs up folders to encrypted, deduplicated repositories on
// local disks, SFTP servers, Google Cloud Storage and S3-compatible buckets.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/sched"
	"github.com/helloguille/backup-code/internal/ui"
)

var version = "0.1.0"

var root = &cobra.Command{
	Use:   cfg.Name,
	Short: "Encrypted, deduplicated backups of folder sets to many storages",
	Long: cfg.Name + ` backs up named sets of folders to one or more storages, each on its own
schedule, keeping files encrypted (XChaCha20-Poly1305) and deduplicated
(content-defined chunking). Folders can carry a .backup.json policy.

Run without arguments to open the dashboard, with the assistant built in.

Config:   ` + cfg.Path() + `
State:    ` + cfg.StateDir(),
	Version:       version,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return ui.Run(cmd.Context())
	},
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	cfg.MoveLegacy() // what still has the old name (bak) moves once
	if exe, err := os.Executable(); err == nil {
		if err := sched.MoveLegacy(exe); err != nil {
			fmt.Fprintln(os.Stderr, cfg.Name+": moving the hourly job:", err)
		}
	}
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, cfg.Name+":", err)
		os.Exit(1)
	}
}

// loadConfig reads the config and brings it in step with the disks first.
func loadConfig() (*cfg.Config, error) {
	c, err := cfg.Load()
	if err == nil {
		ops.Tidy(c, logSource)
	}
	return c, err
}

// logSource names who runs this command in the journal: "auto" for the
// hourly job, "cli" otherwise.
var logSource = "cli"

// logf writes a progress line with a timestamp, and to the journal.
func logf(format string, args ...any) {
	fmt.Printf("%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	ops.Journal(logSource, format, args...)
}
