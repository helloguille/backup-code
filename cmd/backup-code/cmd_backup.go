package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	var to string
	var due bool
	cmd := &cobra.Command{
		Use:   "backup [set...]",
		Short: "Back up sets now (all of their targets, or --to one storage)",
		Long: `Back up the named sets, or every set when none is named.

  backup-code backup                    every set to every target
  backup-code backup projects --to ssd  one set to one storage
  backup-code backup --due              only what the schedules say is due, then the
                                monthly check; this is what the scheduler runs`,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if due {
				logSource = "auto"
				return ops.RunDue(cmd.Context(), c, logf)
			}
			sets := args
			if len(sets) == 0 {
				sets = c.SetNames()
			}
			var errs []error
			for _, s := range sets {
				set, ok := c.Sets[s]
				if !ok {
					return fmt.Errorf("no set called %q", s)
				}
				var targets []string
				for t := range set.Targets {
					if to == "" || to == t {
						targets = append(targets, t)
					}
				}
				sort.Strings(targets)
				if len(targets) == 0 {
					return fmt.Errorf("set %q has no target %q", s, to)
				}
				for _, t := range targets {
					if err := backupOne(cmd, c, s, t); err != nil {
						logf("%s → %s failed: %v", s, t, err)
						errs = append(errs, err)
					}
				}
			}
			return errors.Join(errs...)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "only this storage")
	cmd.Flags().BoolVar(&due, "due", false, "run only what is due")
	root.AddCommand(cmd)
}

func backupOne(cmd *cobra.Command, c *cfg.Config, set, storage string) error {
	prog := &archiver.Progress{}
	done := make(chan struct{})
	go func() { // a live progress line on terminals
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				fmt.Print("\r\033[K")
				return
			case <-t.C:
				cur := prog.Current()
				if len(cur) > 60 {
					cur = "…" + cur[len(cur)-59:]
				}
				fmt.Printf("\r\033[K  %d files, %s read  %s", prog.Files.Load(), ops.HumanBytes(prog.BytesRead.Load()), cur)
			}
		}
	}()
	res, err := ops.Backup(cmd.Context(), c, set, storage, prog, func(f string, a ...any) {
		fmt.Print("\r\033[K")
		logf(f, a...)
	})
	close(done)
	time.Sleep(10 * time.Millisecond)
	if err != nil {
		return err
	}
	s := res.Snapshot.Summary
	fmt.Printf("  files: %d new, %d changed, %d unchanged; %d dirs; %d excluded\n", s.FilesNew, s.FilesChanged, s.FilesUnchanged, s.Dirs, s.Excluded)
	fmt.Printf("  size:  %s in snapshot, %s read, %s stored (%d blobs) in %s\n",
		ops.HumanBytes(s.TotalBytes), ops.HumanBytes(s.BytesRead), ops.HumanBytes(s.BytesAdded), s.BlobsAdded, s.End.Sub(s.Start).Round(time.Second))
	if n := len(s.Warnings); n > 0 {
		fmt.Printf("  %d warnings:\n    %s\n", n, strings.Join(first(s.Warnings, 10), "\n    "))
	}
	return nil
}

func first(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], fmt.Sprintf("… %d more", len(s)-n))
	}
	return s
}
