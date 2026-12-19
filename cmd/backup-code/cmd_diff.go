package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/diff"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/repository"
)

func init() {
	var set string
	cmd := &cobra.Command{
		Use:   "diff [storage] [from] [to]",
		Short: "Show what changed between two snapshots",
		Long:  "Lists the files added, changed and removed. Whatever you leave out is asked for.",
		Example: `backup-code diff  # asks for everything
backup-code diff {storage} --set {set}  # asks for the two snapshots
backup-code diff {storage} latest~1 latest --set {set}  # the last backup's changes`,
		Args: needArgs(0, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			in := bufio.NewReader(os.Stdin)
			ask := isTerminal(os.Stdin)
			storage := ""
			if len(args) > 0 {
				storage = args[0]
			} else {
				names := c.StorageNames()
				if len(names) == 0 {
					return fmt.Errorf("no storages in the config")
				}
				labels := make([]string, len(names))
				for i, n := range names {
					labels[i] = n + "  " + storageWhere(c, n)
				}
				i, err := pick(in, ask, "Storage", labels, 0)
				if err != nil {
					return err
				}
				storage = names[i]
			}
			snaps, err := ops.Snapshots(cmd.Context(), c, storage)
			if err != nil {
				return err
			}
			var a, b *bak.Snapshot
			if len(args) == 3 {
				if a, err = ops.FindSnapshot(snaps, set, args[1]); err != nil {
					return err
				}
				if b, err = ops.FindSnapshot(snaps, set, args[2]); err != nil {
					return err
				}
			} else {
				if len(args) == 2 {
					return fmt.Errorf("give both snapshots, or none to choose them")
				}
				if a, b, err = pickPair(in, ask, snaps, set); err != nil {
					return err
				}
			}
			repo, err := ops.OpenPair(cmd.Context(), c, storage, a, b)
			if err != nil {
				return err
			}
			defer repo.Close()
			return printDiff(cmd.Context(), repo, a, b)
		},
	}
	cmd.Flags().StringVar(&set, "set", "", "the `set` that latest and latest~N refer to")
	root.AddCommand(cmd)
}

// pickPair asks for the set (unless given or only one), then the snapshot
// to compare from and the newer one to compare to.
func pickPair(in *bufio.Reader, ask bool, snaps bak.Snapshots, set string) (a, b *bak.Snapshot, err error) {
	if set == "" {
		var sets []string
		seen := map[string]bool{}
		for _, sn := range snaps {
			if !seen[sn.Set] {
				seen[sn.Set] = true
				sets = append(sets, sn.Set)
			}
		}
		if len(sets) == 0 {
			return nil, nil, fmt.Errorf("no snapshots on this storage yet")
		}
		var two []string // only sets with something to compare
		for _, s := range sets {
			if len(snaps.OfSet(s)) >= 2 {
				two = append(two, s)
			}
		}
		if len(two) == 0 {
			return nil, nil, fmt.Errorf("every set has one snapshot here so far (%s): nothing to compare until the next backup", strings.Join(sets, ", "))
		}
		sets = two
		labels := make([]string, len(sets))
		for i, s := range sets {
			n := len(snaps.OfSet(s))
			labels[i] = fmt.Sprintf("%s  (%d snapshots)", s, n)
		}
		i, err := pick(in, ask, "Set", labels, 0)
		if err != nil {
			return nil, nil, err
		}
		set = sets[i]
	}
	list := snaps.OfSet(set) // newest first
	if len(list) < 2 {
		return nil, nil, fmt.Errorf("%s has %d snapshot here: nothing to compare yet", set, len(list))
	}
	label := func(sn *bak.Snapshot) string {
		l := sn.Time.Local().Format("2006-01-02 15:04") + "  " + sn.ID().Str()
		if s := sn.Summary; s != nil {
			l += fmt.Sprintf("  %d files, %s", s.TotalFiles, ops.HumanBytes(s.TotalBytes))
		}
		return l
	}
	older := list[1:] // the "from" side: anything but the newest
	labels := make([]string, len(older))
	for i, sn := range older {
		labels[i] = label(sn)
	}
	i, err := pick(in, ask, "Compare from", labels, 0)
	if err != nil {
		return nil, nil, err
	}
	a = older[i]
	var newer bak.Snapshots // the "to" side: only later ones
	for _, sn := range list {
		if sn.Time.After(a.Time) {
			newer = append(newer, sn)
		}
	}
	labels = make([]string, len(newer))
	for i, sn := range newer {
		labels[i] = label(sn)
	}
	j, err := pick(in, ask, "Compare to", labels, 0)
	if err != nil {
		return nil, nil, err
	}
	return a, newer[j], nil
}

// pick shows a numbered list and reads a choice; Enter takes def. With one
// choice, or when not asking, the default is used without a prompt only if
// there is nothing to choose.
func pick(in *bufio.Reader, ask bool, title string, labels []string, def int) (int, error) {
	if len(labels) == 1 {
		fmt.Printf("%s: %s\n", title, labels[0])
		return 0, nil
	}
	if !ask {
		return 0, fmt.Errorf("%s not given (run it in a terminal to choose, or pass it as an argument)", strings.ToLower(title))
	}
	fmt.Println(title + ":")
	for i, l := range labels {
		fmt.Printf("  %d. %s\n", i+1, l)
	}
	for {
		fmt.Printf("Choose 1-%d [%d]: ", len(labels), def+1)
		line, err := in.ReadString('\n')
		line = strings.TrimSpace(line)
		if line == "" {
			if err != nil {
				return 0, fmt.Errorf("cancelled")
			}
			return def, nil
		}
		if n, e := strconv.Atoi(line); e == nil && n >= 1 && n <= len(labels) {
			fmt.Println()
			return n - 1, nil
		}
		fmt.Println("  not one of the numbers above")
	}
}

// isTerminal reports a real terminal (not a pipe, a file or /dev/null).
func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// storageWhere is a short hint of where a storage lives.
func storageWhere(c *cfg.Config, name string) string {
	s := c.Storages[name]
	if s == nil {
		return ""
	}
	switch {
	case s.OnDisk():
		return "(disk)"
	case s.Bucket != "":
		return "(" + s.Type + " " + s.Bucket + ")"
	case s.Host != "":
		return "(" + s.Host + ")"
	}
	return "(" + s.Path + ")"
}

func printDiff(ctx context.Context, repo *repository.Repository, a, b *bak.Snapshot) error {
	fmt.Printf("comparing %s (%s) → %s (%s)\n", a.ID().Str(), a.Time.Local().Format("2006-01-02 15:04"), b.ID().Str(), b.Time.Local().Format("2006-01-02 15:04"))
	st, err := diff.Trees(ctx, repo, a.Tree, b.Tree, func(ch diff.Change) {
		suffix := ""
		if ch.Dir {
			suffix = "/"
		}
		fmt.Printf("%c  %s%s  %s\n", ch.Kind, ch.Path, suffix, ops.HumanBytes(ch.Size))
	})
	if err != nil {
		return err
	}
	fmt.Printf("\n%d added, %d removed, %d modified | +%s −%s\n", st.Added, st.Removed, st.Modified, ops.HumanBytes(st.AddedBytes), ops.HumanBytes(st.RemovedBytes))
	return nil
}
