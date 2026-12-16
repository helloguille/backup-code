package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	var yes, keep bool
	cmd := &cobra.Command{
		Use:   "migrate <set> [storage]",
		Short: "Move a set's snapshots after its encryption changed",
		Long: `When a set's "encryption" changes ("none" for unencrypted, or left out for
encrypted), its snapshots are still in the other repository of each storage,
and its backups wait. migrate copies them, oldest first, with their dates,
checks each copy, then asks before removing the old ones.

  backup-code migrate photos                 every storage of the set
  backup-code migrate photos 2022-files      one storage
  backup-code migrate photos --yes           remove the old snapshots without asking
  backup-code migrate photos --keep-old      leave them (they still show in backup-code snapshots)

Run it again after an interruption: snapshots already copied are skipped.`,
		Args: needArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			set, ok := c.Sets[args[0]]
			if !ok {
				return fmt.Errorf("no set called %q (have: %s)", args[0], strings.Join(c.SetNames(), ", "))
			}
			var storages []string
			if len(args) == 2 {
				storages = []string{args[1]}
			} else {
				for name := range set.Targets {
					storages = append(storages, name)
				}
			}
			in := bufio.NewReader(os.Stdin)
			for _, st := range storages {
				if ok, why := ops.Available(c, st); !ok {
					fmt.Printf("%s: %s, skipped\n", st, why)
					continue
				}
				kind := "encrypted"
				if set.Open() {
					kind = "unencrypted"
				}
				logf("%s on %s: moving the snapshots to the %s repository", args[0], st, kind)
				res, err := ops.Migrate(cmd.Context(), c, args[0], st, logf)
				if err != nil {
					return err
				}
				logf("%d copied, %d were already there; checked: every file's data is in place", res.Copied, res.Skipped)
				if res.Location != "" {
					logf("readable copy: %s", res.Location)
				}
				if res.Old == 0 || keep {
					continue
				}
				if !yes {
					fmt.Printf("Remove the %d old %s snapshots of %s from %s? [y/N] ", res.Old, other(kind), args[0], st)
					a, _ := in.ReadString('\n')
					if strings.ToLower(strings.TrimSpace(a)) != "y" {
						fmt.Println("kept; remove them later with: backup-code migrate " + args[0] + " " + st + " --yes")
						continue
					}
				}
				n, err := ops.RemoveMigrated(cmd.Context(), c, args[0], st, logf)
				if err != nil {
					return err
				}
				logf("removed %d old snapshots", n)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "remove the old snapshots without asking")
	cmd.Flags().BoolVar(&keep, "keep-old", false, "leave the old snapshots where they are")
	root.AddCommand(cmd)
}

func other(kind string) string {
	if kind == "encrypted" {
		return "unencrypted"
	}
	return "encrypted"
}
