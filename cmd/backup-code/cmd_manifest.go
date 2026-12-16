package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	root.AddCommand(&cobra.Command{
		Use:   "manifest [storage...]",
		Short: "Rewrite the readable manifest (manifest.json) on storages",
		Long: `Every backup and prune rewrites manifest.json at the top
of the storage: a plain list of snapshots with dates, sets, folders, file
counts and sizes, readable without backup-code or the password. The files
themselves stay encrypted.

Turn it off with "manifest": false in the config, for all storages or for
one storage; this command then removes the manifest. With no arguments it
updates every connected storage.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				args = c.StorageNames()
			}
			for _, name := range args {
				if ok, why := ops.Available(c, name); !ok {
					fmt.Printf("%s: skipped (%s)\n", name, why)
					continue
				}
				if err := ops.RefreshManifest(cmd.Context(), c, name); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				state := "written"
				if !c.WriteManifest(name) {
					state = "off (removed)"
				}
				fmt.Printf("%s: manifest %s\n", name, state)
			}
			return nil
		},
	})
}
