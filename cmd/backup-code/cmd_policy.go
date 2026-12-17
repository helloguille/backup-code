package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	policy := &cobra.Command{
		Use:   "policy",
		Short: "Rules in a folder: .backup.json",
		Long: `A .backup.json file in a folder changes how that folder and everything below
it is backed up:

  {
    "skip": false,                      leave the whole folder out
    "exclude": ["tiles/", "*.log"],     patterns relative to this folder
    "only_storages": ["ssd"],           back up only to these storages
    "skip_storages": ["gbucket"],       never send to these storages
    "max_file_size": "500MB",           skip larger files
    "note": "map tiles, can be rebuilt" shown in the dashboard
  }`,
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "Find every .backup.json under the configured sets",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			for _, e := range ops.FindPolicies(ctx, c) {
				if e.Error != "" {
					fmt.Printf("%s\n  ERROR %s\n", e.Dir, e.Error)
					continue
				}
				fmt.Printf("%s  [%v]\n  %s\n", e.Dir, e.Sets, e.Policy.Summary())
			}
			return nil
		},
	}
	show := &cobra.Command{
		Use:     "show <folder>",
		Short:   "Print a folder's rules",
		Example: "backup-code policy show ~/code/shop",
		Args:    needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := cfg.LoadPolicy(expand(args[0]))
			if err != nil {
				return err
			}
			if p == nil {
				fmt.Println("no policy")
				return nil
			}
			printJSON(p)
			return nil
		},
	}
	edit := &cobra.Command{
		Use:     "edit <folder>",
		Short:   "Write a folder's rules in $EDITOR, then check them",
		Example: "backup-code policy edit ~/code/shop",
		Args:    needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p := filepath.Join(expand(args[0]), cfg.PolicyFile)
			if _, err := os.Stat(p); os.IsNotExist(err) {
				if err := os.WriteFile(p, []byte(cfg.PolicyTemplate), 0o644); err != nil {
					return err
				}
			}
			if err := editFile(p); err != nil {
				return err
			}
			if _, err := cfg.LoadPolicy(filepath.Dir(p)); err != nil {
				return err
			}
			fmt.Println("policy ok")
			return nil
		},
	}
	policy.AddCommand(list, show, edit)
	root.AddCommand(policy)
}
