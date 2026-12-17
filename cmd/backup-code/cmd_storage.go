package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	storage := &cobra.Command{Use: "storage", Short: "Rename storages"}
	storage.AddCommand(&cobra.Command{
		Use:   "rename <old> <new>",
		Short: "Rename a storage, and its disk with it",
		Long: `Renames a storage everywhere backup-code keeps its name: the config, the
sets' targets, its keyring password and its history. Snapshots are not
touched. A storage alone on a disk has the disk's name, so the disk is
renamed too (it must be plugged in); if that fails, nothing changes.`,
		Example: "backup-code storage rename {storage} Backups",
		Args:    needArgs(2, 2),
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
