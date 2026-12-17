package cfg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	gflock "github.com/gofrs/flock"

	"github.com/zalando/go-keyring"
)

// RunState records what happened for one (set, storage) pair.
type RunState struct {
	LastStart    time.Time `json:"last_start,omitzero"`
	LastSuccess  time.Time `json:"last_success,omitzero"`
	LastError    string    `json:"last_error,omitempty"`
	LastErrorAt  time.Time `json:"last_error_at,omitzero"`
	LastSnapshot string    `json:"last_snapshot,omitempty"`
	Files        int64     `json:"files,omitempty"`
	Bytes        int64     `json:"bytes,omitempty"`     // size of the files in the snapshot
	NewBytes     int64     `json:"new_bytes,omitempty"` // bytes actually uploaded (after dedup + compression)
	Warnings     int       `json:"warnings,omitempty"`
	Duration     string    `json:"duration,omitempty"`
	// Open: the last backup went to the no-password repository. When the
	// storage's encryption changes, the snapshots are in the other one until
	// they are migrated (backup-code migrate).
	Open bool `json:"open,omitempty"`
}

// VerifyState records the last verification of one storage.
type VerifyState struct {
	At      time.Time `json:"at,omitzero"`
	OK      bool      `json:"ok"`
	Summary string    `json:"summary,omitempty"`
}

// State is ~/.local/state/bak/state.json.
type State struct {
	Runs   map[string]*RunState    `json:"runs"`
	Verify map[string]*VerifyState `json:"verify"`
}

// StateDir holds state, locks and logs.
func StateDir() string {
	if d := Env("STATE"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "state", Name)
}

func statePath() string { return filepath.Join(StateDir(), "state.json") }

// LoadState reads the state file; a missing file is an empty state.
func LoadState() (*State, error) {
	s := &State{Runs: map[string]*RunState{}, Verify: map[string]*VerifyState{}}
	b, err := os.ReadFile(statePath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	if s.Runs == nil {
		s.Runs = map[string]*RunState{}
	}
	if s.Verify == nil {
		s.Verify = map[string]*VerifyState{}
	}
	return s, nil
}

// UpdateState re-reads the state under a file lock, applies fn and writes it,
// so the TUI and a scheduled run don't overwrite each other.
func UpdateState(fn func(*State)) error {
	if err := os.MkdirAll(StateDir(), 0o700); err != nil {
		return err
	}
	unlock, err := flock(filepath.Join(StateDir(), "state.lock"), true)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := LoadState()
	if err != nil {
		return err
	}
	fn(s)
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, statePath())
}

// Run returns (creating) the run state for a pair.
func (s *State) Run(key string) *RunState {
	r := s.Runs[key]
	if r == nil {
		r = &RunState{}
		s.Runs[key] = r
	}
	return r
}

// LockStorage takes an exclusive lock for writing to a storage from this
// machine. It fails fast if another backup-code process holds it.
func LockStorage(storage string) (func(), error) {
	if err := os.MkdirAll(StateDir(), 0o700); err != nil {
		return nil, err
	}
	unlock, err := flock(filepath.Join(StateDir(), "storage-"+storage+".lock"), false)
	if err != nil {
		return nil, fmt.Errorf("storage %q is busy (another backup-code run is using it)", storage)
	}
	return unlock, nil
}

// flock takes an exclusive lock on path (a lock file), on every system.
func flock(path string, wait bool) (func(), error) {
	l := gflock.New(path)
	var ok bool
	var err error
	if wait {
		err = l.Lock()
		ok = err == nil
	} else {
		ok, err = l.TryLock()
	}
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("locked")
	}
	return func() { _ = l.Unlock() }, nil
}

const keyringService = Name

// Password finds a storage's repository password: $BACKUP_CODE_PASSWORD_<NAME>,
// $BACKUP_CODE_PASSWORD, then the macOS Keychain (service "backup-code", account = storage).
func Password(storage string) (string, error) {
	env := PasswordEnv(storage)
	if v := Env(passwordKey(storage)); v != "" {
		return v, nil
	}
	if v := Env("PASSWORD"); v != "" {
		return v, nil
	}
	v, err := keyring.Get(keyringService, storage)
	if err == nil && v != "" {
		return v, nil
	}
	if v, err := keyring.Get(legacyName, storage); err == nil && v != "" { // kept under the old name: move it
		if keyring.Set(keyringService, storage, v) == nil {
			_ = keyring.Delete(legacyName, storage)
		}
		return v, nil
	}
	return "", fmt.Errorf("no password for storage %q: run `backup-code init %s` (or set %s)", storage, storage, env)
}

// HasPassword reports whether a password is stored without failing.
func HasPassword(storage string) bool {
	hasMu.Lock()
	defer hasMu.Unlock()
	if h, ok := hasCache[storage]; ok && time.Since(h.at) < 30*time.Second {
		return h.ok // the keychain takes ~30 ms a lookup; the dashboard asks on every key
	}
	_, err := Password(storage)
	hasCache[storage] = hasEntry{err == nil, time.Now()}
	return err == nil
}

type hasEntry struct {
	ok bool
	at time.Time
}

var (
	hasMu    sync.Mutex
	hasCache = map[string]hasEntry{}
)

// PasswordProblem says what is wrong with a new password typed twice, or nil.
func PasswordProblem(pw, again string) error {
	switch {
	case pw != again:
		return errors.New("the two passwords differ")
	case len(pw) < 10:
		return errors.New("use at least 10 characters")
	}
	return nil
}

// StorePassword saves a storage's password in the keyring.
func StorePassword(storage, password string) error {
	hasMu.Lock()
	delete(hasCache, storage)
	hasMu.Unlock()
	return keyring.Set(keyringService, storage, password)
}

// PasswordEnv is the environment variable that can hold a storage's
// password: BACKUP_CODE_PASSWORD_ and the name in capitals, other characters as _.
func PasswordEnv(storage string) string { return "BACKUP_CODE_" + passwordKey(storage) }

func passwordKey(storage string) string {
	return "PASSWORD_" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, storage)
}

// CopyPassword copies a storage's Keychain password to a new name; the
// old entry stays until DropPassword. No entry (a password from the
// environment, or an unencrypted storage) is not an error.
func CopyPassword(from, to string) error {
	v, err := keyring.Get(keyringService, from)
	if err != nil || v == "" {
		if v, err = keyring.Get(legacyName, from); err != nil || v == "" { // still under the old name
			return nil
		}
	}
	return StorePassword(to, v)
}

// DropPassword removes a storage's Keychain entry.
func DropPassword(storage string) {
	hasMu.Lock()
	delete(hasCache, storage)
	hasMu.Unlock()
	_ = keyring.Delete(keyringService, storage)
}
