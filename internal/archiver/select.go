// Package archiver turns folders into a snapshot.
package archiver

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/filter"
)

// Entry is a path that will be backed up.
type Entry struct {
	Path  string
	Info  fs.FileInfo
	Rules *filter.Rules // for directories: the rules that apply inside
}

// Excluded is a path that was left out, and why.
type Excluded struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Origin string `json:"origin,omitempty"` // "global", "set", or the .backup.json that says so
	IsDir  bool   `json:"is_dir"`
	Size   int64  `json:"size,omitempty"` // files only
}

// EnterDir applies dir's own .backup.json. ok is false when the policy keeps
// the folder away from storage.
func EnterDir(dir string, rules *filter.Rules, storage string) (inner *filter.Rules, ok bool, reason string, err error) {
	if !rules.ReadsPolicies() {
		return rules, true, "", nil
	}
	pol, err := cfg.LoadPolicy(dir)
	if err != nil {
		return rules, true, "", fmt.Errorf("%s: %w", filepath.Join(dir, cfg.PolicyFile), err)
	}
	if pol.SkipsStorage(storage) {
		why := "skip"
		if !pol.Skip {
			why = "not for " + storage
		}
		return nil, false, why, nil
	}
	inner, err = pol.Apply(rules, dir)
	return inner, true, "", err
}

// Select lists dir and decides, entry by entry, what is backed up.
// Problems with single entries become warnings, not errors.
func Select(dir string, rules *filter.Rules, storage string) (in []Entry, out []Excluded, warnings []string, err error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	sort.Slice(des, func(i, j int) bool { return des[i].Name() < des[j].Name() })
	for _, de := range des {
		p := filepath.Join(dir, de.Name())
		info, err := de.Info()
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		isDir := info.IsDir()
		if ok, why, origin := rules.Why(p, isDir, info.Size()); ok {
			out = append(out, Excluded{Path: p, Reason: why, Origin: origin, IsDir: isDir, Size: sizeIfFile(info)})
			continue
		}
		switch {
		case isDir:
			inner, ok, why, err := EnterDir(p, rules, storage)
			if err != nil {
				warnings = append(warnings, err.Error()+" (policy ignored)")
			}
			if !ok {
				out = append(out, Excluded{Path: p, Reason: why, Origin: filepath.Join(p, cfg.PolicyFile), IsDir: true})
				continue
			}
			in = append(in, Entry{Path: p, Info: info, Rules: inner})
		case info.Mode().IsRegular(), info.Mode()&fs.ModeSymlink != 0:
			in = append(in, Entry{Path: p, Info: info})
		default:
			out = append(out, Excluded{Path: p, Reason: "special file (" + info.Mode().Type().String() + ")"})
		}
	}
	return in, out, warnings, nil
}

func sizeIfFile(fi fs.FileInfo) int64 {
	if fi.Mode().IsRegular() {
		return fi.Size()
	}
	return 0
}
