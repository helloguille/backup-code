package main

import (
	"fmt"
	"os"
	"path/filepath"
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
	disk := &cobra.Command{
		Use:     "disk",
		Aliases: []string{"volume"},
		Short:   "Register disks for backups",
		Long: `A registered disk is a storage with the disk's name, known by its UUID
wherever the system mounts it, so another disk with the same name is never
used by mistake. While it is unplugged, its backups wait instead of failing.
A disk that already holds backups or archives can be registered with
--media: it is never backed up, nor offered as a new disk.

Without a command, this opens the Disks tab of the dashboard: plug a disk
in and it appears there, ready to register.`,
		Example: `backup-code disk  # the Disks tab
backup-code disk add RED /Volumes/RED  # E:\ on Windows, /media/me/RED on Linux
backup-code disk ls`,
		RunE: func(cmd *cobra.Command, _ []string) error { return ui.RunDisks(cmd.Context()) },
	}

	var path string
	var media bool
	var note string
	add := &cobra.Command{
		Use:   "add <name> [mountpoint]",
		Long:  "The disk and its storage share one name: a name other than the disk's renames the disk.",
		Short: "Register a plugged-in disk",
		Example: `backup-code disk add RED /Volumes/RED
backup-code disk add Archive /Volumes/Archive --media --note "photos 2010-2020"  # holds backups: never back it up
backup-code disk add RED  # list the disks you can add`,
		Args: needArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			name := args[0]
			if len(args) == 1 {
				fmt.Println("Which disk? Mounted external disks:")
				printCandidates(c)
				fmt.Printf("\nthen: backup-code disk add %s <mount point from the list>\n", name)
				return nil
			}
			if c.Storages[name] != nil || c.SkipDisks[name] != nil {
				return fmt.Errorf("the name %q is taken", name)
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
			if n := knownAs(c, in.UUID); n != "" {
				return fmt.Errorf("this disk is already registered as %q", n)
			}
			if p := cfg.NameProblem(name); p != "" {
				return fmt.Errorf("name %q: %s", name, p)
			}
			if name != in.Name { // one name: the disk takes it too
				if err := volume.Rename(in.Mount, name); err != nil {
					return fmt.Errorf("%s: %w (use its own name, %q)", in.Name, err, in.Name)
				}
				fmt.Printf("disk %s renamed %s\n", in.Name, name)
				in.Name = name
			}
			if media {
				if c.SkipDisks == nil {
					c.SkipDisks = map[string]*cfg.Disk{}
				}
				c.SkipDisks[name] = &cfg.Disk{UUID: in.UUID, Note: note, Size: in.Size, Added: time.Now()}
				if err := cfg.Save(c); err != nil {
					return err
				}
				fmt.Printf("registered %q: %s holds backups; backup-code will never back it up or suggest it\n", name, in.Name)
				return nil
			}
			if c.Storages == nil {
				c.Storages = map[string]*cfg.Storage{}
			}
			st := &cfg.Storage{Type: "disk", UUID: in.UUID, Note: note, Size: in.Size, Added: time.Now()}
			if path != cfg.Name {
				st.Path = path
			}
			c.Storages[name] = st
			if err := cfg.Save(c); err != nil {
				return err
			}
			fmt.Printf("registered %q: %s (%s, %s, %s free), uuid %s\n", name, in.Name, in.FS, ops.HumanBytes(in.Size), ops.HumanBytes(in.Free), in.UUID)
			fmt.Printf("backups go to %s\nnext: backup-code init %s, then add %q to a set's targets\n", filepath.Join(in.Mount, path), name, name)
			return nil
		},
	}
	add.Flags().StringVar(&path, "path", cfg.Name, "the `folder` on the disk for the backups")
	add.Flags().BoolVar(&media, "media", false, "the disk already holds backups or archives: remember it, never back it up")
	add.Flags().StringVar(&note, "note", "", "what is on the disk, in a few words (`text`), for you and the assistant")

	ls := &cobra.Command{
		Use:   "ls",
		Short: "List the registered disks and whether they are plugged in",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tKIND\tSTATUS\tFREE")
			for _, n := range c.DiskNames() {
				uuid, kind := "", "storage"
				if st := c.Storages[n]; st.OnDisk() {
					uuid = st.UUID
				} else {
					uuid, kind = c.SkipDisks[n].UUID, "skip (holds backups)"
				}
				status, free := "OFFLINE", ""
				if in, ok := volume.Find(uuid); ok {
					status, free = "at "+in.Mount, ops.HumanBytes(in.Free)+" of "+ops.HumanBytes(in.Size)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", n, kind, status, free)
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
		Use:     "rm <name>",
		Short:   "Forget a disk and its storage; the backups stay on the disk",
		Example: "backup-code disk rm {disk}",
		Args:    needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			name := args[0]
			if !c.Storages[name].OnDisk() && c.SkipDisks[name] == nil {
				return fmt.Errorf("no disk called %q (have: %s)", name, strings.Join(c.DiskNames(), ", "))
			}
			for _, p := range c.Pairs() {
				if p.Storage == name {
					return fmt.Errorf("set %q backs up to %q; remove it from the set's targets first", p.Set, name)
				}
			}
			delete(c.Storages, name)
			delete(c.SkipDisks, name)
			if err := cfg.Save(c); err != nil {
				return err
			}
			fmt.Println("unregistered; the data on the disk is untouched")
			return nil
		},
	}
	eject := &cobra.Command{
		Use:     "eject <name>",
		Short:   "Eject a registered disk so it can be unplugged",
		Long:    "When a backup is writing to the disk, it says so and leaves the disk mounted.",
		Example: "backup-code disk eject {disk}",
		Args:    needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if err := ops.EjectDisk(c, args[0]); err != nil {
				return err
			}
			ops.Journal(logSource, "disk %s ejected", args[0])
			fmt.Println("ejected: " + args[0] + " can be unplugged")
			return nil
		},
	}
	disk.AddCommand(add, ls, eject, rm)
	root.AddCommand(disk)
}

func printCandidates(c *cfg.Config) {
	n := 0
	for _, in := range volume.Mounted() {
		if !in.External {
			continue
		}
		if knownAs(c, in.UUID) != "" {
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

// knownAs gives the name of a disk backup-code already knows, or "".
func knownAs(c *cfg.Config, uuid string) string {
	if ns := c.StoragesOn(uuid); len(ns) > 0 {
		return ns[0]
	}
	return c.SkipDiskOf(uuid)
}
