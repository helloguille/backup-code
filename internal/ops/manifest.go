package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/dustin/go-humanize"

	"github.com/helloguille/bak/internal/backend"
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/repository"
)

// The manifest is the one part of a storage anyone can read without bak or
// the password: which snapshots exist, when they were made, and which
// folders they hold. The data itself stays encrypted.
const (
	ManifestText = "MANIFEST.txt"
	ManifestJSON = "manifest.json"
)

type manifest struct {
	Storage   string             `json:"storage"`
	Written   time.Time          `json:"written"`
	Note      string             `json:"note"`
	Snapshots []manifestSnapshot `json:"snapshots"`
}

type manifestSnapshot struct {
	ID       string         `json:"id"`
	Time     time.Time      `json:"time"`
	Set      string         `json:"set"`
	Host     string         `json:"host"`
	Files    int64          `json:"files"`
	Bytes    int64          `json:"bytes"`
	Paths    []manifestPath `json:"paths"`
	Warnings int            `json:"warnings,omitempty"`
}

type manifestPath struct {
	Path  string `json:"path"`
	Files int64  `json:"files,omitempty"` // 0 for snapshots made before per-folder counts
	Bytes int64  `json:"bytes,omitempty"`
}

// WriteManifest rewrites MANIFEST.txt and manifest.json on a storage from
// its snapshots, or removes them when the config turns the manifest off.
func WriteManifest(ctx context.Context, c *cfg.Config, stName string, repo *repository.Repository) error {
	be := repo.Backend()
	txt := backend.Handle{Type: backend.ManifestFile, Name: ManifestText}
	js := backend.Handle{Type: backend.ManifestFile, Name: ManifestJSON}
	if !c.WriteManifest(stName) {
		_ = be.Remove(ctx, txt)
		_ = be.Remove(ctx, js)
		return nil
	}
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return err
	}
	snaps.SortNewestFirst()
	m := manifest{Storage: stName, Written: time.Now(),
		Note: "Written by bak. Only this list is readable; the backed-up files are encrypted. Restore them with bak and the storage password."}
	for _, sn := range snaps {
		ms := manifestSnapshot{ID: sn.ID().Str(), Time: sn.Time, Set: sn.Set, Host: sn.Hostname}
		if s := sn.Summary; s != nil {
			ms.Files, ms.Bytes, ms.Warnings = s.TotalFiles, s.TotalBytes, len(s.Warnings)
		}
		for _, p := range sn.Paths {
			mp := manifestPath{Path: p}
			if s := sn.Summary; s != nil {
				st := s.Paths[p]
				mp.Files, mp.Bytes = st.Files, st.Bytes
			}
			ms.Paths = append(ms.Paths, mp)
		}
		sort.Slice(ms.Paths, func(i, j int) bool { return ms.Paths[i].Path < ms.Paths[j].Path })
		m.Snapshots = append(m.Snapshots, ms)
	}
	j, _ := json.MarshalIndent(m, "", "  ")
	for _, f := range []struct {
		h    backend.Handle
		data []byte
	}{{js, append(j, '\n')}, {txt, []byte(m.text())}} {
		_ = be.Remove(ctx, f.h) // files are saved read-only; replace, never append
		if err := be.Save(ctx, f.h, f.data); err != nil {
			return err
		}
	}
	return nil
}

func (m manifest) text() string {
	var b strings.Builder
	host, _ := os.Hostname()
	fmt.Fprintf(&b, "BAK BACKUP MANIFEST: storage %s\n", m.Storage)
	fmt.Fprintf(&b, "Updated %s by bak on %s.\n\n", m.Written.Format("2006-01-02 15:04 MST"), host)
	b.WriteString("This list is the only readable file here. The backed-up files themselves\n" +
		"are encrypted and deduplicated in data/, index/ and snapshots/. To restore:\n\n" +
		"  bak snapshots " + m.Storage + "\n" +
		"  bak restore " + m.Storage + " <snapshot> --target <folder>\n\n")
	sets := map[string]bool{}
	for _, s := range m.Snapshots {
		sets[s.Set] = true
	}
	fmt.Fprintf(&b, "%d snapshots of %d sets, newest first.\n", len(m.Snapshots), len(sets))
	if len(m.Snapshots) == 0 {
		return b.String()
	}
	width := 20
	for _, s := range m.Snapshots {
		for _, p := range s.Paths {
			width = max(width, len(p.Path))
		}
	}
	width = min(width, 80)
	for _, s := range m.Snapshots {
		fmt.Fprintf(&b, "\n%s  set %s  snapshot %s  from %s\n", s.Time.Local().Format("2006-01-02 15:04"), s.Set, s.ID, s.Host)
		for _, p := range s.Paths {
			if p.Files == 0 && p.Bytes == 0 {
				fmt.Fprintf(&b, "  %s\n", p.Path)
				continue
			}
			fmt.Fprintf(&b, "  %-*s  %12s files  %10s\n", width, p.Path, humanize.Comma(p.Files), HumanBytes(p.Bytes))
		}
		fmt.Fprintf(&b, "  %-*s  %12s files  %10s", width, "total", humanize.Comma(s.Files), HumanBytes(s.Bytes))
		if s.Warnings > 0 {
			fmt.Fprintf(&b, "  (%d files could not be read)", s.Warnings)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// manifestFor opens a storage and rewrites its manifest.
func manifestFor(ctx context.Context, c *cfg.Config, stName string) error {
	repo, err := Open(ctx, c, stName)
	if err != nil {
		return err
	}
	defer repo.Close()
	return WriteManifest(ctx, c, stName, repo)
}

// RefreshManifest rewrites the manifest of one storage (bak manifest).
func RefreshManifest(ctx context.Context, c *cfg.Config, stName string) error {
	unlock, err := cfg.LockStorage(stName)
	if err != nil {
		return err
	}
	defer unlock()
	return manifestFor(ctx, c, stName)
}
