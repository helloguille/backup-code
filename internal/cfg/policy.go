package cfg

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dustin/go-humanize"

	"github.com/helloguille/backup-code/internal/filter"
)

// PolicyFile is the name of the per-directory policy file.
const PolicyFile = ".backup.json"

// Policy is the content of a .backup.json file. It applies to the folder it
// sits in and everything below it.
type Policy struct {
	// Skip leaves this whole folder out of every backup.
	Skip bool `json:"skip,omitempty"`
	// Exclude holds patterns relative to this folder (same syntax as config excludes).
	Exclude []string `json:"exclude,omitempty"`
	// OnlyStorages: back this folder up only to these storages.
	OnlyStorages []string `json:"only_storages,omitempty"`
	// SkipStorages: never send this folder to these storages.
	SkipStorages []string `json:"skip_storages,omitempty"`
	// MaxFileSize skips larger files below this folder, e.g. "500MB".
	MaxFileSize string `json:"max_file_size,omitempty"`
	// Note is free text, shown in the TUI.
	Note string `json:"note,omitempty"`
}

// LoadPolicy reads dir/.backup.json. A missing file returns (nil, nil), and
// so does a dir that is a file (an include like ~/.zshrc has no policy).
func LoadPolicy(dir string) (*Policy, error) {
	if fi, err := os.Stat(dir); err == nil && !fi.IsDir() {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, PolicyFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParsePolicy(b)
}

func ParsePolicy(b []byte) (*Policy, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p Policy
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("%s: %w", PolicyFile, err)
	}
	if p.MaxFileSize != "" {
		if _, err := humanize.ParseBytes(p.MaxFileSize); err != nil {
			return nil, fmt.Errorf("%s: max_file_size %q: %w", PolicyFile, p.MaxFileSize, err)
		}
	}
	for _, pat := range p.Exclude {
		if err := filter.Validate(pat); err != nil {
			return nil, err
		}
	}
	return &p, nil
}

// SavePolicy validates and writes dir/.backup.json.
func SavePolicy(dir string, p *Policy) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if _, err := ParsePolicy(b); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, PolicyFile), append(b, '\n'), 0o644)
}

// SkipsStorage reports whether the policy keeps its folder away from storage.
func (p *Policy) SkipsStorage(storage string) bool {
	if p == nil {
		return false
	}
	if p.Skip {
		return true
	}
	if len(p.OnlyStorages) > 0 && !slices.Contains(p.OnlyStorages, storage) {
		return true
	}
	return slices.Contains(p.SkipStorages, storage)
}

// Summary is a one-line description for lists.
func (p *Policy) Summary() string {
	if p == nil {
		return ""
	}
	var parts []string
	if p.Skip {
		parts = append(parts, "skip folder")
	}
	if len(p.Exclude) > 0 {
		parts = append(parts, "exclude "+strings.Join(p.Exclude, " "))
	}
	if len(p.OnlyStorages) > 0 {
		parts = append(parts, "only → "+strings.Join(p.OnlyStorages, ","))
	}
	if len(p.SkipStorages) > 0 {
		parts = append(parts, "not → "+strings.Join(p.SkipStorages, ","))
	}
	if p.MaxFileSize != "" {
		parts = append(parts, "max "+p.MaxFileSize)
	}
	if p.Note != "" {
		parts = append(parts, "“"+p.Note+"”")
	}
	return strings.Join(parts, " | ")
}

// PolicyTemplate is what `backup-code policy new` writes.
const PolicyTemplate = `{
  "exclude": ["cache/", "*.log"],
  "skip_storages": [],
  "note": ""
}
`

// Apply returns rules extended with this policy for everything below dir.
func (p *Policy) Apply(r *filter.Rules, dir string) (*filter.Rules, error) {
	if p == nil {
		return r, nil
	}
	return r.With(dir, p.Exclude, p.MaxFileSize)
}
