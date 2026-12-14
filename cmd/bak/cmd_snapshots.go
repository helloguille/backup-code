package main

import (
	"fmt"
	"os"
	"path"
	"text/tabwriter"

	"github.com/helloguille/bak/internal/archiver"
	"github.com/helloguille/bak/internal/bak"
	"github.com/helloguille/bak/internal/diff"
	"github.com/helloguille/bak/internal/ops"
	"github.com/spf13/cobra"
)

func init() {
	var set string
	snapshots := &cobra.Command{
		Use:   "snapshots <storage>",
		Short: "List snapshots on a storage",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			repo, err := ops.Open(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			defer repo.Close()
			snaps, err := repo.Snapshots(cmd.Context())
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
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", sn.ID().Str(), sn.Time.Local().Format("2006-01-02 15:04"), sn.Set, files, size, added)
			}
			return w.Flush()
		},
	}
	snapshots.Flags().StringVar(&set, "set", "", "only this set")

	var dset string
	diffCmd := &cobra.Command{
		Use:   "diff <storage> [snapshot-a snapshot-b]",
		Short: "Show what changed between two snapshots",
		Long: `Show what changed between two snapshots. Snapshots are ID prefixes or
latest, latest~1, … within --set. Without snapshots: latest~1 vs latest of --set.`,
		Args: cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			repo, err := ops.Open(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			defer repo.Close()
			snaps, err := repo.Snapshots(cmd.Context())
			if err != nil {
				return err
			}
			ra, rb := "latest~1", "latest"
			if len(args) == 3 {
				ra, rb = args[1], args[2]
			} else if dset == "" {
				return fmt.Errorf("give two snapshots, or --set")
			}
			a, err := ops.FindSnapshot(snaps, dset, ra)
			if err != nil {
				return err
			}
			b, err := ops.FindSnapshot(snaps, dset, rb)
			if err != nil {
				return err
			}
			fmt.Printf("comparing %s (%s) → %s (%s)\n", a.ID().Str(), a.Time.Local().Format("2006-01-02 15:04"), b.ID().Str(), b.Time.Local().Format("2006-01-02 15:04"))
			st, err := diff.Trees(cmd.Context(), repo, a.Tree, b.Tree, func(ch diff.Change) {
				suffix := ""
				if ch.Dir {
					suffix = "/"
				}
				fmt.Printf("%c  %s%s  %s\n", ch.Kind, ch.Path, suffix, ops.HumanBytes(ch.Size))
			})
			if err != nil {
				return err
			}
			fmt.Printf("\n%d added, %d removed, %d modified; +%s −%s\n", st.Added, st.Removed, st.Modified, ops.HumanBytes(st.AddedBytes), ops.HumanBytes(st.RemovedBytes))
			return nil
		},
	}
	diffCmd.Flags().StringVar(&dset, "set", "", "set for latest / latest~N")

	var lset string
	ls := &cobra.Command{
		Use:   "ls <storage> <snapshot> [path]",
		Short: "List files in a snapshot",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			repo, err := ops.Open(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			defer repo.Close()
			snaps, err := repo.Snapshots(cmd.Context())
			if err != nil {
				return err
			}
			sn, err := ops.FindSnapshot(snaps, lset, args[1])
			if err != nil {
				return err
			}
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

	root.AddCommand(snapshots, diffCmd, ls)
}
