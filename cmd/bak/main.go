// Command bak backs up folders to encrypted, deduplicated repositories on
// local disks, SFTP servers, Google Cloud Storage and S3-compatible buckets.
package main

import (
	"context"
	"fmt"
	"github.com/helloguille/bak/internal/ops"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ui"
	"github.com/spf13/cobra"
)

var version = "0.1.0"

var root = &cobra.Command{
	Use:   "bak",
	Short: "Encrypted, deduplicated backups of folder sets to many storages",
	Long: `bak backs up named sets of folders to one or more storages, each on its own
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
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "bak:", err)
		os.Exit(1)
	}
}

func loadConfig() (*cfg.Config, error) { return cfg.Load() }

// logSource names who runs this command in the journal: "auto" for the
// hourly job, "cli" otherwise.
var logSource = "cli"

// logf writes a progress line with a timestamp, and to the journal.
func logf(format string, args ...any) {
	fmt.Printf("%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	ops.Journal(logSource, format, args...)
}
