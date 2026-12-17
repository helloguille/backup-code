package assistant

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/volume"
)

// source is a place holding the user's information, and how backup-code covers it.
type source struct {
	Kind     string `json:"kind"` // home_folder, cloud, external_disk
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"`
	Coverage string `json:"coverage"` // included in a set, left out, not in any set; or the disk's role
	// cloud folders: what is really on this Mac
	LocalSize  string `json:"local_size,omitempty"`
	Files      int64  `json:"files,omitempty"`
	OnlineOnly int64  `json:"online_only_files,omitempty"` // placeholders, not downloaded
	Partial    bool   `json:"counted_partly,omitempty"`
	Note       string `json:"note,omitempty"`
}

// findSources lists home folders, cloud accounts synced to this Mac and
// external disks, each with what backup-code does with it today.
func findSources(ctx context.Context, c *cfg.Config) []source {
	home, _ := os.UserHomeDir()
	var out []source
	cover := func(p string) string {
		switch ops.Classify(c, p) {
		case ops.Included:
			return "included in a set"
		case ops.Excluded:
			return "inside a set but left out"
		}
		return "not in any set"
	}

	clouds := cloudFolders(home)
	for p, name := range clouds {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		s := source{Kind: "cloud", Name: name, Path: tilde(home, p), Coverage: cover(p)}
		bytes, files, online, partial := localContent(ctx, p, 5*time.Second)
		s.LocalSize, s.Files, s.OnlineOnly, s.Partial = ops.HumanBytes(bytes), files, online, partial
		if online > 0 {
			s.Note = "online-only files have no local copy: a backup of this folder would skip or download them; back up the account from the cloud, or make the folder available offline first"
		}
		out = append(out, s)
	}

	// Home folders (app data folders are listed, but rarely backed up whole).
	if des, err := os.ReadDir(home); err == nil {
		for _, d := range des {
			if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
				continue
			}
			p := filepath.Join(home, d.Name())
			out = append(out, source{Kind: "home_folder", Name: d.Name(), Path: tilde(home, p), Coverage: cover(p)})
		}
	}

	// External disks.
	for _, in := range volume.Mounted() {
		if !in.External {
			continue
		}
		s := source{Kind: "external_disk", Name: in.Name, Path: in.Mount, Coverage: "unregistered: ask the user what it holds"}
		if n := c.SkipDiskOf(in.UUID); n != "" {
			s.Coverage = "skip disk (" + n + "): holds backups or archives, never a source"
			s.Note = c.SkipDisks[n].Note
		}
		if ns := c.StoragesOn(in.UUID); len(ns) > 0 {
			s.Coverage = "backup-code storage (" + strings.Join(ns, ", ") + "): where backups go"
			s.Note = c.Storages[ns[0]].Note
		}
		if in.TimeMachine {
			s.Coverage = "Time Machine disk"
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// localContent measures what of a synced folder is really on this Mac,
// within budget.
func localContent(ctx context.Context, dir string, budget time.Duration) (bytes, files, online int64, partial bool) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files++
		if onlineOnly(info) {
			online++
			return nil
		}
		bytes += info.Size()
		return nil
	})
	return bytes, files, online, err != nil
}

func tilde(home, p string) string {
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + filepath.ToSlash(p[len(home):])
	}
	return p
}

// cloudFolders finds where cloud accounts sync to on this system, as
// folder → "Provider (account)".
func cloudFolders(home string) map[string]string {
	out := map[string]string{}
	add := func(p, name string) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out[p] = name
		}
	}
	// folders named after the provider, optionally "-account" or " - account"
	scan := func(dir string, providers ...string) {
		des, _ := os.ReadDir(dir)
		for _, d := range des {
			for _, pr := range providers {
				if n := d.Name(); n == pr || strings.HasPrefix(n, pr+"-") || strings.HasPrefix(n, pr+" - ") {
					name := pr
					if acct := strings.TrimLeft(strings.TrimPrefix(n, pr), "- "); acct != "" {
						name += " (" + acct + ")"
					}
					add(filepath.Join(dir, n), name)
				}
			}
		}
	}
	switch runtime.GOOS {
	case "darwin":
		add(filepath.Join(home, "Library/Mobile Documents/com~apple~CloudDocs"), "iCloud Drive")
		scan(filepath.Join(home, "Library/CloudStorage"), "GoogleDrive", "Dropbox", "OneDrive", "Box", "pCloud")
		scan(home, "Dropbox")
	case "windows":
		add(filepath.Join(home, "iCloudDrive"), "iCloud Drive")
		scan(home, "OneDrive", "Dropbox", "Google Drive", "Box", "Nextcloud")
	default: // Linux and others
		scan(home, "Dropbox", "OneDrive", "Nextcloud", "pCloudDrive", "Insync", "Google Drive", "MEGA")
		if des, err := os.ReadDir(filepath.Join("/run/user", fmt.Sprint(os.Getuid()), "gvfs")); err == nil {
			for _, d := range des { // GNOME Online Accounts mounts
				if strings.HasPrefix(d.Name(), "google-drive:") {
					add(filepath.Join("/run/user", fmt.Sprint(os.Getuid()), "gvfs", d.Name()), "Google Drive (GNOME, "+strings.TrimPrefix(d.Name(), "google-drive:")+")")
				}
			}
		}
	}
	return out
}
