package ops

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/helloguille/backup-code/internal/backend"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/repository"
)

// The manifest is the one part of a storage anyone can read without backup-code or
// the password: which snapshots exist, when they were made, and which
// folders they hold. The data itself stays encrypted.
const ManifestJSON = "manifest.json"

// oldManifestText was written next to it before; it is removed on sight.
const oldManifestText = "MANIFEST.txt"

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

// WriteManifest rewrites manifest.json on a storage from its snapshots, or
// removes it when the config turns the manifest off.
func WriteManifest(ctx context.Context, c *cfg.Config, stName string, repo *repository.Repository) error {
	be := repo.Backend()
	txt := backend.Handle{Type: backend.ManifestFile, Name: oldManifestText}
	js := backend.Handle{Type: backend.ManifestFile, Name: ManifestJSON}
	_ = be.Remove(ctx, txt)
	if !c.WriteManifest(stName) {
		_ = be.Remove(ctx, js)
		return nil
	}
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return err
	}
	snaps.SortNewestFirst()
	m := manifest{Storage: stName, Written: time.Now(),
		Note: "Written by backup-code. Only this list is readable; the backed-up files are encrypted. Restore them with backup-code and the storage password."}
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
	_ = be.Remove(ctx, js) // files are saved read-only; replace, never append
	return be.Save(ctx, js, append(j, '\n'))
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

// RefreshManifest rewrites the manifest of one storage (backup-code manifest).
func RefreshManifest(ctx context.Context, c *cfg.Config, stName string) error {
	unlock, err := cfg.LockStorage(stName)
	if err != nil {
		return err
	}
	defer unlock()
	return manifestFor(ctx, c, stName)
}
