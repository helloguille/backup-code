// Package backup-code holds the core data model shared by every other package:
// content IDs, blobs, trees, nodes and snapshots.
package bak

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/zeebo/blake3"
)

// ID is a 32-byte content address.
type ID [32]byte

// Hash is the unkeyed BLAKE3 hash, used to name stored files (packs, index,
// snapshots) after their encrypted bytes, so storage can be checked without the key.
func Hash(data []byte) ID { return ID(blake3.Sum256(data)) }

func (id ID) String() string { return hex.EncodeToString(id[:]) }

// Str is the short form shown to people.
func (id ID) Str() string { return hex.EncodeToString(id[:4]) }

func (id ID) IsNull() bool { return id == ID{} }

func ParseID(s string) (ID, error) {
	var id ID
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(id) {
		return id, fmt.Errorf("invalid id %q", s)
	}
	copy(id[:], b)
	return id, nil
}

func (id ID) MarshalJSON() ([]byte, error) { return json.Marshal(id.String()) }

func (id *ID) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := ParseID(s)
	*id = v
	return err
}

// IDSet is a set of IDs.
type IDSet map[ID]struct{}

func (s IDSet) Has(id ID) bool { _, ok := s[id]; return ok }
func (s IDSet) Insert(id ID)   { s[id] = struct{}{} }

// BlobType tells file content apart from directory listings.
type BlobType uint8

const (
	DataBlob BlobType = 1
	TreeBlob BlobType = 2
)

func (t BlobType) String() string {
	switch t {
	case DataBlob:
		return "data"
	case TreeBlob:
		return "tree"
	}
	return fmt.Sprintf("blob(%d)", uint8(t))
}

func (t BlobType) MarshalJSON() ([]byte, error) { return json.Marshal(t.String()) }

func (t *BlobType) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	switch s {
	case "data":
		*t = DataBlob
	case "tree":
		*t = TreeBlob
	default:
		return fmt.Errorf("unknown blob type %q", s)
	}
	return nil
}

// BlobHandle names one blob.
type BlobHandle struct {
	ID   ID
	Type BlobType
}

func (h BlobHandle) String() string { return h.Type.String() + "/" + h.ID.Str() }

// BlobSet is a set of blob handles.
type BlobSet map[BlobHandle]struct{}

func (s BlobSet) Has(h BlobHandle) bool { _, ok := s[h]; return ok }
func (s BlobSet) Insert(h BlobHandle)   { s[h] = struct{}{} }

// Node types.
const (
	NodeFile    = "file"
	NodeDir     = "dir"
	NodeSymlink = "symlink"
)

// Node is one entry of a directory.
type Node struct {
	Name       string    `json:"name"`
	Type       string    `json:"type"`
	Mode       uint32    `json:"mode"`
	ModTime    time.Time `json:"mtime"`
	Size       uint64    `json:"size,omitempty"`
	Inode      uint64    `json:"inode,omitempty"`
	LinkTarget string    `json:"linktarget,omitempty"`
	Content    []ID      `json:"content,omitempty"` // data blobs, in order
	Subtree    *ID       `json:"subtree,omitempty"` // tree blob of a directory
}

// SameFile reports whether n is very likely unchanged from old, so its content
// can be reused without reading the file again (restic's change detection).
func (n *Node) SameFile(old *Node) bool {
	return old != nil && old.Type == NodeFile && n.Type == NodeFile &&
		n.Size == old.Size && n.ModTime.Equal(old.ModTime) && n.Inode == old.Inode
}

// Tree is a directory listing, stored as a blob. Identical directories
// produce identical bytes, so unchanged folders are deduplicated for free.
type Tree struct {
	Nodes []*Node `json:"nodes"`
}

// Sort orders nodes by name so serialisation is deterministic.
func (t *Tree) Sort() {
	sort.Slice(t.Nodes, func(i, j int) bool { return t.Nodes[i].Name < t.Nodes[j].Name })
}

// Find returns the node called name, or nil.
func (t *Tree) Find(name string) *Node {
	if t == nil {
		return nil
	}
	i := sort.Search(len(t.Nodes), func(i int) bool { return t.Nodes[i].Name >= name })
	if i < len(t.Nodes) && t.Nodes[i].Name == name {
		return t.Nodes[i]
	}
	return nil
}

// Snapshot is one backup of one set.
type Snapshot struct {
	Time     time.Time        `json:"time"`
	Tree     ID               `json:"tree"`
	Parent   *ID              `json:"parent,omitempty"`
	Set      string           `json:"set"`
	Paths    []string         `json:"paths"`
	Hostname string           `json:"hostname"`
	Username string           `json:"username"`
	Summary  *SnapshotSummary `json:"summary,omitempty"`

	id ID // name of the snapshot file, set when loaded or saved

	// Open is set when it was loaded from a no-password repository.
	Open bool `json:"-"`
}

func (s *Snapshot) ID() ID      { return s.id }
func (s *Snapshot) SetID(id ID) { s.id = id }

// SnapshotSummary holds the statistics of the run that made a snapshot.
type SnapshotSummary struct {
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
	FilesNew       int64     `json:"files_new"`
	FilesChanged   int64     `json:"files_changed"`
	FilesUnchanged int64     `json:"files_unchanged"`
	Dirs           int64     `json:"dirs"`
	Excluded       int64     `json:"excluded"`
	TotalFiles     int64     `json:"total_files"`
	TotalBytes     int64     `json:"total_bytes"` // size of all files in the snapshot
	BlobsAdded     int64     `json:"blobs_added"` // new blobs written
	BytesAdded     int64     `json:"bytes_added"` // new bytes written (compressed + encrypted)
	BytesRead      int64     `json:"bytes_read"`  // file bytes actually read
	Warnings       []string  `json:"warnings,omitempty"`
	// Paths: files and bytes below each backed-up folder.
	Paths map[string]PathStat `json:"paths,omitempty"`
}

// PathStat counts what one backed-up folder holds.
type PathStat struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Snapshots sorts newest first.
type Snapshots []*Snapshot

func (s Snapshots) SortNewestFirst() {
	sort.SliceStable(s, func(i, j int) bool { return s[i].Time.After(s[j].Time) })
}

// OfSet returns the snapshots of one set, newest first.
func (s Snapshots) OfSet(set string) Snapshots {
	var out Snapshots
	for _, sn := range s {
		if sn.Set == set {
			out = append(out, sn)
		}
	}
	out.SortNewestFirst()
	return out
}
