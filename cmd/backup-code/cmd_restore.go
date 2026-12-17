package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/bak"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/checker"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/restorer"
)

func init() {
	var target, include, set string
	restore := &cobra.Command{
		Use:   "restore <storage> <snapshot>",
		Short: "Restore a snapshot, or one folder of it",
		Long: `Restores into --target and keeps full paths: /Users/me/code/shop restored
to ~/restore lands in ~/restore/Users/me/code/shop. Nothing is written over
the original files unless --target is /. The Snapshots tab of the dashboard
restores to the original place, keeping current versions renamed.`,
		Example: `backup-code restore {storage} latest --set {set} --target ~/restore
backup-code restore {storage} 3fa2c1d0 --include ~/Documents/taxes --target ~/restore  # one folder`,
		Args: needArgs(2, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if target == "" {
				return fmt.Errorf("--target is required")
			}
			c, err := loadConfig()
			if err != nil {
				return err
			}
			repo, sn, _, err := ops.OpenRef(cmd.Context(), c, args[0], set, args[1])
			if err != nil {
				return err
			}
			defer repo.Close()
			if include != "" {
				include = bak.SnapshotPath(expand(include))
			}
			target = expand(target)
			logf("restoring %s (%s, %s) to %s", sn.ID().Str(), sn.Set, sn.Time.Local().Format("2006-01-02 15:04"), target)
			st := &restorer.Stats{}
			if err := restorer.Restore(cmd.Context(), repo, sn, target, include, st); err != nil {
				return err
			}
			logf("restored %d files, %d folders, %s", st.Files.Load(), st.Dirs.Load(), ops.HumanBytes(st.Bytes.Load()))
			return nil
		},
	}
	restore.Flags().StringVar(&target, "target", "", "the `folder` to restore into")
	restore.Flags().StringVar(&include, "include", "", "restore only this `path`, as it was backed up")
	restore.Flags().StringVar(&set, "set", "", "the `set` that latest and latest~N refer to")

	var readData float64
	var compare int
	check := &cobra.Command{
		Use:   "check <storage>",
		Short: "Verify a storage: structure, data, and files byte for byte",
		Long: `Always checks the structure: every snapshot's trees decrypt and every
blob they need is there. --read-data also downloads a share of the data and
decrypts it; --compare restores random unchanged files in memory and
compares them with the ones on disk. The hourly job runs a check
(--read-data 5 --compare 10) on every storage not checked for 30 days.`,
		Example: `backup-code check {storage}  # structure only, fast
backup-code check {storage} --read-data 5 --compare 20
backup-code check {storage} --read-data 100  # everything, slow on cloud storage`,
		Args: needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			res, err := ops.Verify(cmd.Context(), c, args[0], checker.Options{
				ReadDataPercent: readData, CompareFiles: compare,
				Report: func(s string) { logf("%s", s) },
			})
			if err != nil {
				return err
			}
			fmt.Print(res.Problems())
			fmt.Println(res.Summary())
			if !res.OK() {
				return fmt.Errorf("check found %d errors", len(res.Errors))
			}
			return nil
		},
	}
	check.Flags().Float64Var(&readData, "read-data", 0, "download and verify this `percent` of the data")
	check.Flags().IntVar(&compare, "compare", 0, "compare this many `files` per set with the disk")

	var dry bool
	forget := &cobra.Command{
		Use:   "forget <storage>",
		Short: "Apply the keep rules on a storage, then free the space",
		Example: `backup-code forget {storage} -n  # show what would go
backup-code forget {storage}`,
		Args: needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			return ops.ForgetAndPrune(cmd.Context(), c, args[0], dry, logf)
		},
	}
	forget.Flags().BoolVarP(&dry, "dry-run", "n", false, "only show what would be removed")

	root.AddCommand(restore, check, forget)
}

func expand(p string) string {
	if len(p) > 1 && p[:2] == "~/" {
		h, _ := os.UserHomeDir()
		p = filepath.Join(h, p[2:])
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}
