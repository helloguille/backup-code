package archiver

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/helloguille/backup-code/internal/filter"
)

// ScanResult describes what a backup would include, without reading files.
type ScanResult struct {
	Files, Dirs   int64
	Bytes         int64
	ExcludedCount int64
	ExcludedBytes int64      // files only; excluded folders are not measured
	Excluded      []Excluded // largest / folder exclusions first, capped
	Largest       []DirSize  // biggest included folders, up to 3 levels deep
	Folders       []DirSize  // the folders directly inside the scanned paths
	Warnings      []string
	Truncated     bool // stopped at the context deadline
}

// DirSize is a folder and the bytes it contributes.
type DirSize struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
}

// Scan walks paths with the same rules as a backup and totals what would be
// stored. It stops early (Truncated) when ctx expires.
func Scan(ctx context.Context, paths []string, rules *filter.Rules, storage string) *ScanResult {
	r := &ScanResult{}
	var dirs []DirSize
	var walk func(dir string, rules *filter.Rules, depth int) (int64, int64)
	walk = func(dir string, rules *filter.Rules, depth int) (bytes, files int64) {
		if ctx.Err() != nil {
			r.Truncated = true
			return
		}
		r.Dirs++
		in, out, warns, err := Select(dir, rules, storage)
		if err != nil {
			r.Warnings = append(r.Warnings, err.Error())
			return
		}
		r.Warnings = append(r.Warnings, warns...)
		r.ExcludedCount += int64(len(out))
		for _, e := range out {
			r.ExcludedBytes += e.Size
		}
		r.Excluded = append(r.Excluded, out...)
		for _, e := range in {
			if e.Info.IsDir() {
				b, f := walk(e.Path, e.Rules, depth+1)
				bytes, files = bytes+b, files+f
				continue
			}
			if e.Info.Mode().IsRegular() {
				bytes += e.Info.Size()
			}
			files++
		}
		if depth <= 3 {
			dirs = append(dirs, DirSize{Path: dir, Bytes: bytes, Files: files})
		}
		if depth == 1 {
			r.Folders = append(r.Folders, DirSize{Path: dir, Bytes: bytes, Files: files})
		}
		return
	}
	for _, p := range paths {
		info, err := os.Lstat(p)
		if err != nil {
			r.Warnings = append(r.Warnings, err.Error())
			continue
		}
		if !info.IsDir() {
			r.Files++
			r.Bytes += info.Size()
			continue
		}
		inner, ok, why, err := EnterDir(p, rules, storage)
		if err != nil {
			r.Warnings = append(r.Warnings, err.Error())
		}
		if !ok {
			r.Excluded = append(r.Excluded, Excluded{Path: p, Reason: why, Origin: filepath.Join(p, ".backup.json"), IsDir: true})
			r.ExcludedCount++
			continue
		}
		b, f := walk(p, inner, 0)
		r.Bytes += b
		r.Files += f
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Bytes > dirs[j].Bytes })
	sort.Slice(r.Folders, func(i, j int) bool { return r.Folders[i].Bytes > r.Folders[j].Bytes })
	// Keep the biggest, skipping folders whose parent is already listed with
	// nearly the same size (they say nothing new).
	for _, d := range dirs {
		if len(r.Largest) >= 15 {
			break
		}
		redundant := false
		for _, l := range r.Largest {
			if strings.HasPrefix(l.Path, d.Path+string(filepath.Separator)) && l.Bytes*10 >= d.Bytes*9 {
				redundant = true
			}
		}
		if !redundant {
			r.Largest = append(r.Largest, d)
		}
	}
	sort.SliceStable(r.Excluded, func(i, j int) bool {
		a, b := r.Excluded[i], r.Excluded[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		return a.Size > b.Size
	})
	if len(r.Excluded) > 2000 {
		r.Excluded = r.Excluded[:2000]
	}
	if len(r.Warnings) > 50 {
		r.Warnings = r.Warnings[:50]
	}
	return r
}
