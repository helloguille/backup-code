package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	storage := &cobra.Command{Use: "storage", Short: "Manage storages"}
	storage.AddCommand(&cobra.Command{
		Use:   "rename <old> <new>",
		Short: "Give a storage a new name (and its disk, so they stay one name)",
		Long: `Renames a storage everywhere backup-code keeps its name: the config, the sets'
targets, its Keychain password and its backup history. Snapshots are not
touched.

A storage alone on a disk carries the disk's name: the disk is renamed too
(it must be plugged in), and when that cannot be done nothing changes.

  backup-code storage rename archive Backups`,
		Args: needArgs(2, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if err := ops.RenameStorage(c, args[0], args[1]); err != nil {
				return err
			}
			ops.Journal("cli", "storage %s renamed %s", args[0], args[1])
			fmt.Printf("%s is now %s\n", args[0], args[1])
			return nil
		},
	})
	root.AddCommand(storage)
}
