package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ops"
	"github.com/helloguille/bak/internal/ui"
	"github.com/spf13/cobra"
)

func init() {
	status := &cobra.Command{
		Use:   "status",
		Short: "Show every set → storage with its last run and next due time",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			st, err := cfg.LoadState()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "SET\tSTORAGE\tSCHEDULE\tLAST OK\tNEXT\tSIZE\tSTATUS")
			for _, r := range ui.Rows(c, st, time.Now()) {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Set, r.Storage, r.Schedule, r.LastOK, r.Next, r.Size, r.Status)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			for _, name := range c.StorageNames() {
				if v := st.Verify[name]; v != nil {
					fmt.Printf("check %-10s %s  %s\n", name, v.At.Local().Format("2006-01-02"), v.Summary)
				}
			}
			return nil
		},
	}

	preview := &cobra.Command{
		Use:   "preview <set> [storage]",
		Short: "Show what a backup would include and leave out, without reading files",
		Args:  cobra.RangeArgs(1, 2),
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

	example := &cobra.Command{
		Use:   "example",
		Short: "Print an example config",
		Run:   func(*cobra.Command, []string) { fmt.Print(cfg.Example) },
	}

	config := &cobra.Command{
		Use:   "config",
		Short: "Open the config in $EDITOR and validate it afterwards",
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
	root.AddCommand(status, preview, example, config)
}

func first2[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func editFile(p string) error {
	ed := os.Getenv("EDITOR")
	if ed == "" {
		ed = "vi"
	}
	c := exec.Command("sh", "-c", ed+` "$1"`, "sh", p)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}
