package main

import (
	"errors"
	"fmt"
	"os"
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
		Short: "Back up sets now",
		Long:  "Back up the named sets, or every set, to each storage it goes to.",
		Example: `backup-code backup  # every set to every storage
backup-code backup {set} --to {storage}  # one set to one storage
backup-code backup --due  # only what is due, as the hourly job does`,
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
	cmd.Flags().StringVar(&to, "to", "", "back up only to this `storage`")
	cmd.Flags().BoolVar(&due, "due", false, "run only what the schedules say is due, then any monthly check")
	root.AddCommand(cmd)
}

func backupOne(cmd *cobra.Command, c *cfg.Config, set, storage string) error {
	prog := &archiver.Progress{}
	// A live progress line, only on a terminal: in a file or a pipe the
	// escape codes would be noise.
	live := isTerminal(os.Stdout)
	clearLine := func() {
		if live {
			fmt.Print("\r\033[K")
		}
	}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				clearLine()
				return
			case <-t.C:
				if !live {
					continue
				}
				cur := []rune(prog.Current())
				if len(cur) > 60 {
					cur = append([]rune("…"), cur[len(cur)-59:]...)
				}
				fmt.Printf("\r\033[K  %d files, %s read  %s", prog.Files.Load(), ops.HumanBytes(prog.BytesRead.Load()), string(cur))
			}
		}
	}()
	res, err := ops.Backup(cmd.Context(), c, set, storage, prog, func(f string, a ...any) {
		clearLine()
		logf(f, a...)
	})
	close(done)
	<-stopped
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
