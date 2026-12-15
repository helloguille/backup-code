package main

import (
	"fmt"
	"github.com/helloguille/bak/internal/bak"
	"os"
	"path/filepath"

	"github.com/helloguille/bak/internal/checker"
	"github.com/helloguille/bak/internal/ops"
	"github.com/helloguille/bak/internal/restorer"
	"github.com/spf13/cobra"
)

func init() {
	var target, include, set string
	restore := &cobra.Command{
		Use:   "restore <storage> <snapshot>",
		Short: "Restore a snapshot (or one path of it) into a folder",
		Long: `Restore a snapshot into --target, keeping full paths: restoring
/Users/me/webapps/pms to ~/restore gives ~/restore/Users/me/webapps/pms.
It never writes over the original location unless --target is /.

  bak restore ssd latest --set projects --target ~/restore
  bak restore ssd 3fa2c1d0 --include ~/webapps/pms/config --target ~/restore`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if target == "" {
				return fmt.Errorf("--target is required")
			}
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
			sn, err := ops.FindSnapshot(snaps, set, args[1])
			if err != nil {
				return err
			}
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
	restore.Flags().StringVar(&target, "target", "", "folder to restore into")
	restore.Flags().StringVar(&include, "include", "", "only this path (absolute, as backed up)")
	restore.Flags().StringVar(&set, "set", "", "set for latest / latest~N")

	var readData float64
	var compare int
	check := &cobra.Command{
		Use:   "check <storage>",
		Short: "Verify a storage: structure, data, and restore-compare",
		Long: `Verify a storage's repository:

  structure    every snapshot's trees decrypt and every blob they need is indexed
  --read-data  download this percentage of packs; check hashes, decrypt every blob
  --compare    restore N random unchanged files per set in memory and compare
               them byte for byte with the files on disk

  bak check ssd                          structure only (fast)
  bak check ssd --read-data 100          everything (slow on cloud storage)
  bak check gbucket --read-data 5 --compare 20`,
		Args: cobra.ExactArgs(1),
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
	check.Flags().Float64Var(&readData, "read-data", 0, "percent of pack files to download and verify")
	check.Flags().IntVar(&compare, "compare", 0, "files per set to compare with the local disk")

	var dry bool
	forget := &cobra.Command{
		Use:   "forget <storage>",
		Short: "Apply every target's keep rules on a storage, then prune",
		Args:  cobra.ExactArgs(1),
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
