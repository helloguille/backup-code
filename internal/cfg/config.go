// Package cfg loads and validates backup-code's configuration, per-directory
// .backup.json policies, run state and repository passwords.
package cfg

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/helloguille/backup-code/internal/filter"
)

// Config is the whole of ~/.config/bak/config.json.
type Config struct {
	Storages map[string]*Storage `json:"storages"`
	Sets     map[string]*Set     `json:"sets"`
	// SkipDisks are disks that already hold backups or archives (photo
	// archives, exports, other tools' backups): known, so they are never
	// taken for new disks, and never backed up.
	SkipDisks     map[string]*Disk `json:"skip_disks,omitempty"`
	GlobalExclude []string         `json:"global_exclude,omitempty"`
	// Policies: read the .backup.json file of every folder (default true).
	Policies *bool `json:"policies,omitempty"`
	// Manifest: after each backup, write manifest.json to
	// the storage, unencrypted, listing snapshots, dates, folders and file
	// counts, so anyone can see what is there without backup-code (default true).
	Manifest  *bool           `json:"manifest,omitempty"`
	Assistant AssistantConfig `json:"assistant,omitzero"`

	// Volumes is the old way to register disks, read only to upgrade.
	Volumes  map[string]*legacyVolume `json:"volumes,omitempty"`
	upgraded bool
}

// AssistantConfig tunes the built-in Claude assistant.
type AssistantConfig struct {
	Model  string `json:"model,omitempty"`  // default claude-opus-5-5
	Effort string `json:"effort,omitempty"` // low|medium|high|xhigh|max
}

// Disk is a disk backup-code knows, recognised by its UUID wherever it
// mounts, whatever its name.
type Disk struct {
	UUID  string    `json:"uuid"`
	Note  string    `json:"note,omitempty"`
	Size  int64     `json:"size,omitempty"`
	Added time.Time `json:"added,omitzero"`
}

// Storage is one place backups are written to. Each storage holds one
// deduplicated repository shared by all sets that target it.
type Storage struct {
	Type string `json:"type"` // disk | local | sftp | gcs | s3

	// Encrypted is chosen when the storage is set up (backup-code init, or
	// i in Disks): true needs a password; false lets anyone with the
	// storage read the backups. Left out: not set up yet.
	Encrypted *bool `json:"encrypted,omitempty"`

	// disk: an external disk, found by UUID wherever it mounts. A storage
	// alone on its disk has the disk's name. Path is the folder inside it
	// (default backup-code).
	UUID string `json:"uuid,omitempty"`

	// local and sftp: the folder.
	Path string `json:"path,omitempty"`

	// sftp: Host is "user@host" or "user@host:port"; Path is the remote folder.
	Host     string `json:"host,omitempty"`
	Identity string `json:"identity,omitempty"` // private key file; ssh-agent is tried first

	// gcs and s3
	Bucket string `json:"bucket,omitempty"`
	Prefix string `json:"prefix,omitempty"`

	// s3
	Endpoint     string `json:"endpoint,omitempty"` // e.g. s3.amazonaws.com, fsn1.your-objectstorage.com
	Region       string `json:"region,omitempty"`
	Profile      string `json:"profile,omitempty"`        // ~/.aws/credentials profile
	AccessKeyEnv string `json:"access_key_env,omitempty"` // env var holding the access key
	SecretKeyEnv string `json:"secret_key_env,omitempty"` // env var holding the secret key
	Insecure     bool   `json:"insecure,omitempty"`       // plain http (local MinIO only)

	// Manifest overrides the global "manifest" for this storage.
	Manifest *bool `json:"manifest,omitempty"`
	// Uploads in parallel; default 8 (disk and local 4).
	Parallel int `json:"parallel,omitempty"`

	// disk: what is on it, its size and when it was registered.
	Note  string    `json:"note,omitempty"`
	Size  int64     `json:"size,omitempty"`
	Added time.Time `json:"added,omitzero"`

	// Volume is the old reference to a registered disk, read only to upgrade.
	Volume string `json:"volume,omitempty"`
}

// IsFolder reports a storage that is a folder on this computer: on an
// external disk, or local.
func (s *Storage) IsFolder() bool { return s != nil && (s.Type == "disk" || s.Type == "local") }

// Open reports a storage set up without a password: its backups go to the
// no-password repository (see OpenKey), which anyone with the storage can
// read; on a disk backup-code also keeps a readable copy of each set's
// latest snapshot.
func (s *Storage) Open() bool { return s != nil && s.Encrypted != nil && !*s.Encrypted }

// OnDisk reports whether the storage is on an external disk.
func (s *Storage) OnDisk() bool { return s != nil && s.Type == "disk" }

// Set is a named group of folders backed up together.
type Set struct {
	Include []string `json:"include"`
	Exclude []string `json:"exclude,omitempty"`
	// Policies overrides the global "policies" for this set.
	Policies *bool              `json:"policies,omitempty"`
	Targets  map[string]*Target `json:"targets"`
	// RequiresEncrypted keeps the set off unencrypted storages: a target
	// with "encrypted": false is a config error.
	RequiresEncrypted bool `json:"requires_encrypted,omitempty"`
	// Encryption is the old per-set choice, dropped when the config loads:
	// encryption is a storage's now.
	Encryption string `json:"encryption,omitempty"`
}

// OpenKey is the published passphrase of the no-password repositories, so
// they open with backup-code alone, also without this config.
const OpenKey = "bak-open" // written into every unencrypted repository: it keeps the old name

// OpenVariant is where the no-password repository lives next to the
// storage's password repository: the same place with "-open" appended.
func (s *Storage) OpenVariant() *Storage {
	o := *s
	switch s.Type {
	case "gcs", "s3":
		p := strings.Trim(s.Prefix, "/")
		if p == "" {
			p = Name
		}
		o.Prefix = p + "-open"
	default:
		p := strings.TrimRight(s.Path, `/\`)
		if p == "" {
			p = Name
		}
		o.Path = p + "-open"
	}
	return &o
}

// LatestVariant is the folder of the readable copies, for local storages.
func (s *Storage) LatestVariant() *Storage {
	o := *s.OpenVariant()
	o.Path = strings.TrimSuffix(o.Path, "-open") + "-latest"
	return &o
}

// Target says how often a set goes to one storage and how much history stays.
type Target struct {
	Schedule string    `json:"schedule"` // hourly|daily|weekly|monthly|yearly|manual or a duration like 12h
	Keep     Retention `json:"keep,omitempty"`
}

// Retention follows the usual grandfather-father-son scheme. In JSON it can be
// a plain number (keep that many latest snapshots) or an object.
type Retention struct {
	Last    int `json:"last,omitempty"`
	Hourly  int `json:"hourly,omitempty"`
	Daily   int `json:"daily,omitempty"`
	Weekly  int `json:"weekly,omitempty"`
	Monthly int `json:"monthly,omitempty"`
	Yearly  int `json:"yearly,omitempty"`
}

func (r *Retention) UnmarshalJSON(b []byte) error {
	if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
		*r = Retention{Last: n}
		return nil
	}
	type plain Retention
	return json.Unmarshal(b, (*plain)(r))
}

func (r Retention) IsZero() bool { return r == Retention{} }

func (r Retention) String() string {
	if r.IsZero() {
		return "keep all"
	}
	var parts []string
	add := func(n int, s string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, s))
		}
	}
	add(r.Last, "last")
	add(r.Hourly, "hourly")
	add(r.Daily, "daily")
	add(r.Weekly, "weekly")
	add(r.Monthly, "monthly")
	add(r.Yearly, "yearly")
	return strings.Join(parts, ", ")
}

// Dir is the config folder: $BACKUP_CODE_HOME or ~/.config/backup-code.
func Dir() string {
	if d := Env("HOME"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", Name)
}

// Path is the config file location ($BACKUP_CODE_CONFIG overrides).
func Path() string {
	if p := Env("CONFIG"); p != "" {
		return p
	}
	return filepath.Join(Dir(), "config.json")
}

// Load reads and validates the config.
func Load() (*Config, error) {
	b, err := os.ReadFile(Path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no config at %s: run `backup-code config` to start from an example, or open backup-code and ask the assistant", Path())
	}
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// ExtraTextError means text follows the config's closing brace, often a
// brace too many before it.
type ExtraTextError struct{ Offset int64 }

func (e *ExtraTextError) Error() string {
	return "text after the end of the config (a } too many before it?)"
}

// Parse decodes and validates config JSON (unknown fields are errors, so typos surface).
func Parse(b []byte) (*Config, error) {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF { // one object, nothing after it
		return nil, fmt.Errorf("config: %w", &ExtraTextError{Offset: dec.InputOffset()})
	}
	c.upgrade()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Save validates and writes the config atomically, keeping a .bak copy of the old one.
func Save(c *Config) error {
	c.upgraded = false
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Policies == nil { // write the defaults out, so the switches are visible
		on := true
		c.Policies = &on
	}
	if c.Manifest == nil {
		on := true
		c.Manifest = &on
	}
	b, err := c.Marshal()
	if err != nil {
		return err
	}
	return WriteConfigFile(b)
}

// WriteConfigFile replaces the config file with text as it is (the Plan
// tab keeps the user's own layout), keeping a .bak copy of the old one.
func WriteConfigFile(text []byte) error {
	p := Path()
	if old, err := os.ReadFile(p); err == nil {
		_ = WritePrivate(p+".bak", old)
	}
	return WritePrivate(p, text)
}

// WritePrivate writes a file only its owner can read, whole or not at all:
// to a temporary file first, renamed into place. Its folder is made too.
func WritePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	err := os.WriteFile(tmp, data, 0o600)
	if err == nil {
		err = os.Chmod(tmp, 0o600) // WriteFile keeps the mode of a file left there
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (c *Config) Marshal() ([]byte, error) {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Validate checks references, types and schedules.
func (c *Config) Validate() error {
	var errs []string
	for name, s := range c.Storages {
		if p := NameProblem(name); p != "" {
			errs = append(errs, fmt.Sprintf("storage %q: %s", name, p))
		}
		if s == nil {
			errs = append(errs, fmt.Sprintf("storage %q is empty", name))
			continue
		}
		switch s.Type {
		case "disk":
			if s.UUID == "" {
				errs = append(errs, fmt.Sprintf("storage %q: a disk needs its uuid (the Disks tab, or %s disk add, registers it)", name, Name))
			}
			if filepath.IsAbs(s.Path) {
				errs = append(errs, fmt.Sprintf("storage %q: path is a folder inside the disk (like %q), not %q", name, Name, s.Path))
			}
		case "local":
			if s.Path == "" {
				errs = append(errs, fmt.Sprintf("storage %q: local needs a path", name))
			}
		case "sftp":
			if s.Host == "" || s.Path == "" {
				errs = append(errs, fmt.Sprintf("storage %q: sftp needs host and path", name))
			}
		case "gcs":
			if s.Bucket == "" {
				errs = append(errs, fmt.Sprintf("storage %q: gcs needs bucket", name))
			}
		case "s3":
			if s.Bucket == "" || s.Endpoint == "" {
				errs = append(errs, fmt.Sprintf("storage %q: s3 needs endpoint and bucket", name))
			}
		default:
			errs = append(errs, fmt.Sprintf("storage %q: type must be disk, local, sftp, gcs or s3 (got %q)", name, s.Type))
		}
	}
	for name, d := range c.SkipDisks {
		if d == nil || d.UUID == "" {
			errs = append(errs, fmt.Sprintf("skip_disks %q has no uuid", name))
		}
	}
	for name, set := range c.Sets {
		if set == nil {
			errs = append(errs, fmt.Sprintf("set %q is empty", name))
			continue
		}
		if strings.ContainsAny(name, "|/ ") {
			errs = append(errs, fmt.Sprintf("set %q: name may not contain spaces, / or |", name))
		}
		if len(set.Include) == 0 {
			errs = append(errs, fmt.Sprintf("set %q: include is empty", name))
		}
		if len(set.Targets) == 0 {
			errs = append(errs, fmt.Sprintf("set %q: no targets", name))
		}
		for st, t := range set.Targets {
			if _, ok := c.Storages[st]; !ok {
				errs = append(errs, fmt.Sprintf("set %q: target %q is not a defined storage", name, st))
			} else if set.RequiresEncrypted && c.Storages[st].Open() {
				errs = append(errs, fmt.Sprintf("set %q requires encryption, but storage %q is not encrypted", name, st))
			}
			if t == nil {
				errs = append(errs, fmt.Sprintf("set %q: target %q is empty", name, st))
				continue
			}
			if _, err := ParseSchedule(t.Schedule); err != nil {
				errs = append(errs, fmt.Sprintf("set %q target %q: %v", name, st, err))
			}
		}
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return errors.New("invalid config:\n  " + strings.Join(errs, "\n  "))
	}
	return nil
}

// SetNames returns set names sorted.
func (c *Config) SetNames() []string {
	var out []string
	for k := range c.Sets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// StorageNames returns storage names sorted.
func (c *Config) StorageNames() []string {
	var out []string
	for k := range c.Storages {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DiskNames returns the names of every disk backup-code knows, sorted: the
// disk storages and the skip disks.
func (c *Config) DiskNames() []string {
	var out []string
	for k, s := range c.Storages {
		if s.OnDisk() {
			out = append(out, k)
		}
	}
	for k := range c.SkipDisks {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// StoragesOn lists the storages on the disk with this UUID, by name.
func (c *Config) StoragesOn(uuid string) []string {
	var names []string
	for _, n := range c.StorageNames() {
		if s := c.Storages[n]; uuid != "" && s.OnDisk() && strings.EqualFold(s.UUID, uuid) {
			names = append(names, n)
		}
	}
	return names
}

// SkipDiskOf gives the skip disk with this UUID, by name, or "".
func (c *Config) SkipDiskOf(uuid string) string {
	for n, d := range c.SkipDisks {
		if d != nil && uuid != "" && strings.EqualFold(d.UUID, uuid) {
			return n
		}
	}
	return ""
}

// Pair is one (set, storage) job.
type Pair struct {
	Set, Storage string
	Target       *Target
}

func (p Pair) Key() string { return p.Set + "|" + p.Storage }

// Pairs lists every (set, storage) combination, sorted.
func (c *Config) Pairs() []Pair {
	var out []Pair
	for _, s := range c.SetNames() {
		set := c.Sets[s]
		var sts []string
		for st := range set.Targets {
			sts = append(sts, st)
		}
		sort.Strings(sts)
		for _, st := range sts {
			out = append(out, Pair{Set: s, Storage: st, Target: set.Targets[st]})
		}
	}
	return out
}

// Schedule is how often a target should run. Zero means manual only.
type Schedule struct {
	Every  time.Duration
	Months int // monthly / yearly use calendar arithmetic
	Name   string
}

func ParseSchedule(s string) (Schedule, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "manual", "":
		return Schedule{Name: "manual"}, nil
	case "hourly":
		return Schedule{Every: time.Hour, Name: "hourly"}, nil
	case "daily":
		return Schedule{Every: 24 * time.Hour, Name: "daily"}, nil
	case "weekly":
		return Schedule{Every: 7 * 24 * time.Hour, Name: "weekly"}, nil
	case "monthly":
		return Schedule{Months: 1, Name: "monthly"}, nil
	case "yearly":
		return Schedule{Months: 12, Name: "yearly"}, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute {
		return Schedule{}, fmt.Errorf("schedule %q: use hourly, daily, weekly, monthly, yearly, manual or a duration like 6h", s)
	}
	return Schedule{Every: d, Name: s}, nil
}

func (s Schedule) Manual() bool { return s.Every == 0 && s.Months == 0 }

// Next is when a target last successful at `last` is due again. Zero last means due now.
func (s Schedule) Next(last time.Time) time.Time {
	if s.Manual() {
		return time.Time{}
	}
	if last.IsZero() {
		return time.Unix(0, 0)
	}
	if s.Months > 0 {
		// Allow a day of slack so a "monthly" run on the 31st doesn't drift.
		return last.AddDate(0, s.Months, 0).Add(-24 * time.Hour)
	}
	// Ten minutes of slack so an hourly agent tick doesn't skip a daily run.
	return last.Add(s.Every - 10*time.Minute)
}

// ExpandHome turns a leading ~ into the home folder.
func ExpandHome(p string) string { return filter.ExpandHome(p) }

// Example is the starter config `backup-code config` writes when there is none.
const Example = `{
  "storages": {
    "RED":     { "type": "disk",  "uuid": "8F3A2C1E-5B7D-4E9A-9C21-3D6B0A4F7E12", "note": "the red SSD" },
    "gbucket": { "type": "gcs",   "bucket": "my-backups", "prefix": "backup-code" },
    "server":  { "type": "sftp",  "host": "me@backup.example.com", "path": "/srv/backup-code" },
    "r2":      { "type": "s3",    "endpoint": "ACCOUNT.r2.cloudflarestorage.com", "bucket": "backup-code",
                 "access_key_env": "R2_ACCESS_KEY", "secret_key_env": "R2_SECRET_KEY" }
  },
  "global_exclude": [".DS_Store", "node_modules/", ".cache/", "*.tmp"],
  "policies": true,
  "manifest": true,
  "sets": {
    "projects": {
      "include": ["~/code/shop", "~/code/blog"],
      "exclude": ["/backend/cache/", "/log/", "/tmp/", "*.log"],
      "targets": {
        "RED":     { "schedule": "weekly", "keep": { "weekly": 8, "monthly": 6 } },
        "gbucket": { "schedule": "yearly", "keep": 3 }
      }
    },
    "workspace": {
      "include": ["~/workspace", "~/Documents"],
      "targets": { "RED": { "schedule": "daily", "keep": { "daily": 7, "weekly": 4 } } }
    }
  }
}
`

// NameProblem says what is wrong with a storage or disk name, or "".
// Names follow the disk's own label, so spaces, capitals and _ are fine;
// only characters backup-code uses itself, or that cannot be in a file name, are not.
func NameProblem(name string) string {
	switch {
	case name == "":
		return "a name is needed"
	case strings.TrimSpace(name) != name:
		return "no spaces at the start or the end"
	case name == "." || name == "..":
		return "not . or .."
	case len([]rune(name)) > 64:
		return "at most 64 characters"
	case strings.ContainsAny(name, "|/\\:*?\"<>"):
		return `none of | / \ : * ? " < >`
	}
	for _, r := range name {
		if r < 32 || r == 127 {
			return "no control characters"
		}
	}
	return ""
}

// WriteManifest reports whether storage gets a readable manifest: the
// storage's own setting, else the global one, else yes.
func (c *Config) WriteManifest(storage string) bool {
	if st := c.Storages[storage]; st != nil && st.Manifest != nil {
		return *st.Manifest
	}
	if c.Manifest != nil {
		return *c.Manifest
	}
	return true
}

// ReadPolicies reports whether backups of set apply .backup.json files:
// the set's own setting, else the global one, else yes.
func (c *Config) ReadPolicies(set *Set) bool {
	if set != nil && set.Policies != nil {
		return *set.Policies
	}
	if c.Policies != nil {
		return *c.Policies
	}
	return true
}
