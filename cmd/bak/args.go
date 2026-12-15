package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/helloguille/bak/internal/cfg"
	"github.com/spf13/cobra"
)

var argRE = regexp.MustCompile(`[<\[]([a-z-]+)(\.\.\.)?[>\]]`)

// needArgs is cobra.RangeArgs with an error that says what to put and where
// to find it: the sets and storages in the config, the command that lists
// snapshots, and so on.
func needArgs(min, max int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) >= min && len(args) <= max {
			return nil
		}
		names := argRE.FindAllStringSubmatch(cmd.Use, -1)
		var b strings.Builder
		if len(args) < min {
			var missing []string
			for _, n := range names[len(args):min] {
				missing = append(missing, "<"+n[1]+">")
			}
			fmt.Fprintf(&b, "%s needs %s\n", strings.TrimPrefix(cmd.CommandPath(), "bak "), strings.Join(missing, " and "))
		} else {
			fmt.Fprintf(&b, "%s takes at most %d argument%s\n", strings.TrimPrefix(cmd.CommandPath(), "bak "), max, map[bool]string{true: "", false: "s"}[max == 1])
		}
		fmt.Fprintf(&b, "\n  usage     %s %s\n", cmd.Parent().CommandPath(), cmd.Use)
		c, _ := cfg.Load()
		seen := map[string]bool{}
		for _, n := range names {
			if seen[n[1]] {
				continue
			}
			seen[n[1]] = true
			if h := argHint(cmd, n[1], c); h != "" {
				fmt.Fprintf(&b, "  %-9s %s\n", n[1], h)
			}
		}
		return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
	}
}

// argHint says what values an argument takes and how to get them.
func argHint(cmd *cobra.Command, name string, c *cfg.Config) string {
	list := func(xs []string, none string) string {
		if len(xs) == 0 {
			return none
		}
		return strings.Join(xs, ", ")
	}
	switch name {
	case "set":
		if c == nil {
			return "a set from the config (bak config)"
		}
		var sets []string
		for s := range c.Sets {
			sets = append(sets, s)
		}
		sort.Strings(sets)
		return list(sets, "none yet: add one with bak config")
	case "storage":
		if c == nil {
			return "a storage from the config (bak config)"
		}
		return list(c.StorageNames(), "none yet: add one with bak config, or register a disk with bak volume")
	case "snapshot":
		return "an ID from bak snapshots <storage>, or latest, latest~1 … with --set"
	case "path":
		return "a path inside the snapshot; bak ls <storage> <snapshot> lists them"
	case "folder":
		return "a folder, e.g. ~/webapps/pms; bak policy list shows the folders that have one"
	case "mountpoint":
		return "where the disk is mounted, e.g. /Volumes/RED; bak volume detect lists them"
	case "name":
		if cmd.Name() == "rm" {
			if c != nil {
				var vs []string
				for v := range c.Volumes {
					vs = append(vs, v)
				}
				sort.Strings(vs)
				return list(vs, "no disks registered yet")
			}
			return "a registered disk; bak volume ls lists them"
		}
		return "a short name you choose for the disk, e.g. red; bak volume detect lists the disks"
	}
	return ""
}
