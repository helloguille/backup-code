package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/helloguille/backup-code/internal/sys"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	preview := &cobra.Command{
		Use:   "preview <set> [storage]",
		Short: "Show what a backup would include and leave out, and why",
		Long:  "Walks the folders without reading any file, and names the rule behind each exclusion.",
		Example: `backup-code preview {set}
backup-code preview {set} {storage}  # as it goes to one storage, with its folder rules`,
		Args: needArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			storage := ""
			if len(args) == 2 {
				storage = args[1]
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			r, err := ops.Preview(ctx, c, args[0], storage)
			if err != nil {
				return err
			}
			fmt.Printf("%d files in %d folders, %s; %d excluded entries (%s of files)\n", r.Files, r.Dirs, ops.HumanBytes(r.Bytes), r.ExcludedCount, ops.HumanBytes(r.ExcludedBytes))
			if r.Truncated {
				fmt.Println("(stopped after 2 minutes; totals are partial)")
			}
			fmt.Println("\nlargest folders:")
			for _, d := range r.Largest {
				fmt.Printf("  %10s  %s\n", ops.HumanBytes(d.Bytes), d.Path)
			}
			fmt.Println("\nexcluded (folders first):")
			for _, e := range first2(r.Excluded, 25) {
				size := ""
				if e.Size > 0 {
					size = ops.HumanBytes(e.Size)
				}
				from := map[string]string{"global": "global config", "set": "set config"}[e.Origin]
				if from == "" {
					from = e.Origin
				}
				fmt.Printf("  %10s  %s  ← %s  (%s)\n", size, e.Path, e.Reason, from)
			}
			return nil
		},
	}

	config := &cobra.Command{
		Use:   "config",
		Short: "Edit the config in $EDITOR, then check it",
		Long:  "The Plan tab of the dashboard edits the same file, and checks it as you save.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p := cfg.Path()
			if _, err := os.Stat(p); os.IsNotExist(err) {
				_ = os.MkdirAll(filepath.Dir(p), 0o700)
				if err := os.WriteFile(p, []byte(cfg.Example), 0o600); err != nil {
					return err
				}
			}
			if err := editFile(p); err != nil {
				return err
			}
			if _, err := cfg.Load(); err != nil {
				return err
			}
			fmt.Println("config ok")
			return nil
		},
	}
	root.AddCommand(preview, config)
}

func first2[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func editFile(p string) error {
	c := sys.EditorCommand(p)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}
