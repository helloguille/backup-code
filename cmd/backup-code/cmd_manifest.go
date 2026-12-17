package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	root.AddCommand(&cobra.Command{
		Use:   "manifest [storage...]",
		Short: "Rewrite the readable manifest.json on storages",
		Long: `Every backup and prune writes manifest.json at the top of the storage: a
plain list of snapshots with dates, sets, folders, file counts and sizes,
readable without backup-code or the password. The files stay encrypted.

"manifest": false in the config turns it off, for every storage or one;
this command then removes it.`,
		Example: `backup-code manifest  # every connected storage
backup-code manifest {storage}`,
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
