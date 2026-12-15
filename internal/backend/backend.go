// Package backend stores repository files. Every backend sees the same
// layout (restic's):
//
//	config              repository config (encrypted)
//	keys/<id>           master key wrapped with a password
//	snapshots/<id>      snapshots (encrypted)
//	index/<id>          which blob lives where in which pack (encrypted)
//	data/<id[:2]>/<id>  pack files: many encrypted blobs plus an encrypted header
//	MANIFEST.txt        readable list of snapshots (optional, not encrypted)
//	manifest.json       the same for programs
//
// Files are never modified after they are written; names are hashes of
// their content, so any backend can be checked for corruption.
package backend

import (
	"context"
	"errors"
	"fmt"
	"path"
)

// FileType is a kind of repository file.
type FileType int

const (
	ConfigFile FileType = iota
	KeyFile
	SnapshotFile
	IndexFile
	PackFile
	// ManifestFile is a readable, unencrypted file at the root (MANIFEST.txt,
	// manifest.json): it is the one exception to "never modified".
	ManifestFile
)

func (t FileType) String() string {
	return [...]string{"config", "key", "snapshot", "index", "pack", "manifest"}[t]
}

// Handle names one file.
type Handle struct {
	Type FileType
	Name string
}

func (h Handle) String() string { return h.Type.String() + "/" + h.Name }

// Path is the file's location relative to the repository root.
func (h Handle) Path() string {
	switch h.Type {
	case ConfigFile:
		return "config"
	case ManifestFile:
		return h.Name
	case PackFile:
		if len(h.Name) < 2 {
			return path.Join("data", h.Name)
		}
		return path.Join("data", h.Name[:2], h.Name)
	default:
		return path.Join(Dir(h.Type), h.Name)
	}
}

// Dir is the folder holding files of type t.
func Dir(t FileType) string {
	return [...]string{"", "keys", "snapshots", "index", "data", ""}[t]
}

// ErrNotFound is returned (wrapped) for missing files.
var ErrNotFound = errors.New("not found")

// IsNotFound reports whether err means the file does not exist.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

// Backend is a place that stores repository files.
type Backend interface {
	// Location describes the backend for people, e.g. "sftp:me@host:/srv/bak".
	Location() string
	// Save writes a whole file. Files are immutable; Save never overwrites.
	Save(ctx context.Context, h Handle, data []byte) error
	// Load reads length bytes at offset; length 0 means to the end.
	Load(ctx context.Context, h Handle, length int, offset int64) ([]byte, error)
	// Remove deletes a file.
	Remove(ctx context.Context, h Handle) error
	// List calls fn for every file of type t (name, size).
	List(ctx context.Context, t FileType, fn func(name string, size int64) error) error
	// Close releases connections.
	Close() error
}

func notFound(h Handle, err error) error {
	return fmt.Errorf("%s: %w (%v)", h, ErrNotFound, err)
}
