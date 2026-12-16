package repository

import (
	"sync"

	"github.com/helloguille/backup-code/internal/bak"
)

// indexFile is the JSON stored (encrypted) in index/<id>.
type indexFile struct {
	Packs []indexPack `json:"packs"`
}

type indexPack struct {
	ID    bak.ID      `json:"id"`
	Blobs []indexBlob `json:"blobs"`
}

type indexBlob struct {
	ID     bak.ID       `json:"id"`
	Type   bak.BlobType `json:"type"`
	Offset uint32       `json:"offset"`
	Length uint32       `json:"length"`
	RawLen uint32       `json:"raw_length"`
}

// Index maps every blob to its location. It is safe for concurrent use.
type Index struct {
	mu    sync.RWMutex
	blobs map[bak.BlobHandle]PackedBlob
	packs map[bak.ID][]bak.BlobHandle
	files bak.IDSet // index files this was loaded from
}

func newIndex() *Index {
	return &Index{blobs: map[bak.BlobHandle]PackedBlob{}, packs: map[bak.ID][]bak.BlobHandle{}, files: bak.IDSet{}}
}

func (x *Index) add(b PackedBlob) {
	if _, ok := x.blobs[b.BlobHandle]; ok {
		return // duplicates can exist after an interrupted run; first one wins
	}
	x.blobs[b.BlobHandle] = b
	x.packs[b.Pack] = append(x.packs[b.Pack], b.BlobHandle)
}

func (x *Index) merge(f *indexFile) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, p := range f.Packs {
		for _, b := range p.Blobs {
			x.add(PackedBlob{BlobHandle: bak.BlobHandle{ID: b.ID, Type: b.Type}, Pack: p.ID, Offset: b.Offset, Length: b.Length, RawLen: b.RawLen})
		}
	}
}

func (x *Index) addPack(blobs []PackedBlob) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, b := range blobs {
		x.add(b)
	}
}

// Lookup finds a blob.
func (x *Index) Lookup(h bak.BlobHandle) (PackedBlob, bool) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	b, ok := x.blobs[h]
	return b, ok
}

// Has reports whether a blob is stored.
func (x *Index) Has(h bak.BlobHandle) bool { _, ok := x.Lookup(h); return ok }

// Packs returns every pack ID with its blobs.
func (x *Index) Packs() map[bak.ID][]PackedBlob {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make(map[bak.ID][]PackedBlob, len(x.packs))
	for id, hs := range x.packs {
		for _, h := range hs {
			out[id] = append(out[id], x.blobs[h])
		}
	}
	return out
}

// Len is the number of blobs.
func (x *Index) Len() int {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return len(x.blobs)
}

// toFiles splits packs into index files of at most ~50k blobs.
func toFiles(packs map[bak.ID][]PackedBlob) []*indexFile {
	var out []*indexFile
	cur, n := &indexFile{}, 0
	for id, blobs := range packs {
		p := indexPack{ID: id}
		for _, b := range blobs {
			p.Blobs = append(p.Blobs, indexBlob{ID: b.ID, Type: b.Type, Offset: b.Offset, Length: b.Length, RawLen: b.RawLen})
		}
		cur.Packs = append(cur.Packs, p)
		if n += len(blobs); n >= 50000 {
			out, cur, n = append(out, cur), &indexFile{}, 0
		}
	}
	if len(cur.Packs) > 0 {
		out = append(out, cur)
	}
	return out
}
