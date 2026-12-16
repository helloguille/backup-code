package main

import (
	"fmt"
	"os"
	"path"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	var set string
	snapshots := &cobra.Command{
		Use:   "snapshots <storage>",
		Short: "List snapshots on a storage",
		Args:  needArgs(1, 1),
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
	snapshots.Flags().StringVar(&set, "set", "", "only this set")

	var lset string
	ls := &cobra.Command{
		Use:   "ls <storage> <snapshot> [path]",
		Short: "List files in a snapshot",
		Args:  needArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			repo, sn, _, err := ops.OpenRef(cmd.Context(), c, args[0], lset, args[1])
			if err != nil {
				return err
			}
			defer repo.Close()
			tree := sn.Tree
			dir := "/"
			if len(args) == 3 {
				dir = path.Clean(args[2])
				rootT, err := repo.LoadTree(cmd.Context(), sn.Tree)
				if err != nil {
					return err
				}
				n := archiver.FindPath(cmd.Context(), repo, rootT, dir)
				if n == nil || n.Subtree == nil {
					return fmt.Errorf("%s is not a folder in snapshot %s", dir, sn.ID().Str())
				}
				tree = *n.Subtree
			}
			t, err := repo.LoadTree(cmd.Context(), tree)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			for _, n := range t.Nodes {
				name := n.Name
				size := ops.HumanBytes(int64(n.Size))
				switch n.Type {
				case bak.NodeDir:
					name, size = name+"/", ""
				case bak.NodeSymlink:
					name, size = name+" → "+n.LinkTarget, ""
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", n.ModTime.Local().Format("2006-01-02 15:04"), size, path.Join(dir, name))
			}
			return w.Flush()
		},
	}
	ls.Flags().StringVar(&lset, "set", "", "set for latest / latest~N")

	root.AddCommand(snapshots, ls)
}
