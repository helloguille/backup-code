package main

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/ui"
	"github.com/helloguille/backup-code/internal/volume"
)

func init() {
	vol := &cobra.Command{
		Use:   "volume",
		Short: "Register disks by identity, like Docker volumes",
		Long: `A volume is a disk registered under a name. backup-code remembers its UUID and finds
it wherever the system mounts it; a different disk with the same name is never
used by mistake. Storages then point at the volume:

  backup-code volume add red /Volumes/RED       (macOS; /media/me/RED on Linux, E:\ on Windows)
    → "volumes":  { "red": { "uuid": "…", "label": "RED" } }
      "storages": { "red": { "type": "local", "volume": "red", "path": "backup-code" } }

The volume and the storage on it share one name.

While a disk is unplugged, scheduled backups to it wait instead of failing.

Run "backup-code volume" alone to open the dashboard's Disks tab: plug a disk in
and it appears there, ready to register.`,
		RunE: func(cmd *cobra.Command, _ []string) error { return ui.RunDisks(cmd.Context()) },
	}
	detect := &cobra.Command{
		Use:   "detect",
		Short: "Open the Disks tab: detect mounted disks and register them",
		RunE:  func(cmd *cobra.Command, _ []string) error { return ui.RunDisks(cmd.Context()) },
	}

	var path string
	var media bool
	var note string
	add := &cobra.Command{
		Use:   "add <name> [mountpoint]",
		Short: "Register a mounted disk (without a mountpoint: list candidates)",
		Args:  needArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			name := args[0]
			if len(args) == 1 {
				fmt.Println("Which disk? Mounted external disks:")
				printCandidates(c)
				fmt.Printf("\nthen: backup-code volume add %s <mount point from the list>\n", name)
				return nil
			}
			if _, ok := c.Volumes[name]; ok {
				return fmt.Errorf("volume %q is already registered", name)
			}
			in, err := volume.Inspect(expand(args[1]))
			if err != nil {
				return err
			}
			if !in.External {
				return fmt.Errorf("%s is the internal disk; a backup there does not survive the computer", in.Mount)
			}
			if !in.Writable && !media {
				return fmt.Errorf("%s is mounted read-only", in.Mount)
			}
			for n, v := range c.Volumes {
				if strings.EqualFold(v.UUID, in.UUID) {
					return fmt.Errorf("this disk is already registered as %q", n)
				}
			}
			if c.Volumes == nil {
				c.Volumes = map[string]*cfg.Volume{}
			}
			c.Volumes[name] = &cfg.Volume{UUID: in.UUID, Label: in.Name, Size: in.Size, Added: time.Now(), BackupMedia: media, Note: note}
			if media {
				if err := cfg.Save(c); err != nil {
					return err
				}
				fmt.Printf("registered %q: %s as backup media; backup-code will never back it up or suggest it\n", name, in.Name)
				return nil
			}
			if _, ok := c.Storages[name]; ok {
				return fmt.Errorf("the name %q is already used by a storage", name)
			}
			if c.Storages == nil {
				c.Storages = map[string]*cfg.Storage{}
			}
			c.Storages[name] = &cfg.Storage{Type: "local", Volume: name, Path: path}
			if err := cfg.Save(c); err != nil {
				return err
			}
			fmt.Printf("registered %q: %s (%s, %s, %s free), uuid %s\n", name, in.Name, in.FS, ops.HumanBytes(in.Size), ops.HumanBytes(in.Free), in.UUID)
			fmt.Printf("backups go to %s/%s\nnext: backup-code init %s, then add %q to a set's targets\n", in.Mount, path, name, name)
			return nil
		},
	}
	add.Flags().StringVar(&path, "path", cfg.Name, "folder on the disk for the backups")
	add.Flags().BoolVar(&media, "media", false, "the disk already holds backups or archives: remember it, never back it up")
	add.Flags().StringVar(&note, "note", "", "what is on the disk, for you and the assistant")

	ls := &cobra.Command{
		Use:   "ls",
		Short: "List registered disks and whether they are connected",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tLABEL\tSTATUS\tFREE\tSTORAGES")
			for _, n := range c.VolumeNames() {
				v := c.Volumes[n]
				status, free := "OFFLINE", ""
				if in, ok := volume.Find(v.UUID); ok {
					status, free = "at "+in.Mount, ops.HumanBytes(in.Free)+" of "+ops.HumanBytes(in.Size)
				}
				var used []string
				for _, sn := range c.StorageNames() {
					if c.Storages[sn].Volume == n {
						used = append(used, sn)
					}
				}
				uses := strings.Join(used, ", ")
				if v.BackupMedia {
					uses = "backup media (never backed up)"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", n, v.Label, status, free, uses)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			fmt.Println("\nother mounted external disks:")
			printCandidates(c)
			return nil
		},
	}

	rm := &cobra.Command{
		Use:   "rm <name>",
		Short: "Unregister a disk and its storage (the backups stay on the disk)",
		Args:  needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if _, ok := c.Volumes[args[0]]; !ok {
				return fmt.Errorf("no volume %q", args[0])
			}
			for _, sn := range c.StorageNames() {
				if c.Storages[sn].Volume != args[0] {
					continue
				}
				for _, p := range c.Pairs() {
					if p.Storage == sn {
						return fmt.Errorf("set %q backs up to %q; remove it from the set's targets first", p.Set, sn)
					}
				}
				delete(c.Storages, sn)
			}
			delete(c.Volumes, args[0])
			if err := cfg.Save(c); err != nil {
				return err
			}
			fmt.Println("unregistered; the data on the disk is untouched")
			return nil
		},
	}
	vol.AddCommand(detect, add, ls, rm)
	root.AddCommand(vol)
}

func printCandidates(c *cfg.Config) {
	n := 0
	for _, in := range volume.Mounted() {
		if !in.External {
			continue
		}
		known := false
		for _, v := range c.Volumes {
			known = known || strings.EqualFold(v.UUID, in.UUID)
		}
		if known {
			continue
		}
		ro := ""
		if !in.Writable {
			ro = "  (read-only)"
		}
		fmt.Printf("  %-28s %-8s %10s free of %s%s\n", in.Mount, in.FS, ops.HumanBytes(in.Free), ops.HumanBytes(in.Size), ro)
		n++
	}
	if n == 0 {
		fmt.Println("  none")
	}
}
