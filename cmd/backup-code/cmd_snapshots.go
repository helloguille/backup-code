package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	var set string
	snapshots := &cobra.Command{
		Use:   "snapshots <storage>",
		Short: "List the snapshots on a storage",
		Example: `backup-code snapshots {storage}
backup-code snapshots {storage} --set {set}`,
		Args: needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			snaps, err := ops.Snapshots(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			if set != "" {
				snaps = snaps.OfSet(set)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tTIME\tSET\tFILES\tSIZE\tADDED")
			for _, sn := range snaps {
				var files, size, added string
				if s := sn.Summary; s != nil {
					files, size, added = fmt.Sprint(s.TotalFiles), ops.HumanBytes(s.TotalBytes), ops.HumanBytes(s.BytesAdded)
				}
				name := sn.Set
				if sn.Open {
					name += " (unencrypted)"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", sn.ID().Str(), sn.Time.Local().Format("2006-01-02 15:04"), name, files, size, added)
			}
			return w.Flush()
		},
	}
	snapshots.Flags().StringVar(&set, "set", "", "only this `set`")

	root.AddCommand(snapshots)
}
