package repository

import (
	"context"
	"fmt"

	"github.com/helloguille/backup-code/internal/backend"
	"github.com/helloguille/backup-code/internal/bak"
)

// UsedBlobs walks the trees of every snapshot and returns all blobs they reference.
// Trees seen before are skipped, so shared (unchanged) folders cost nothing.
func (r *Repository) UsedBlobs(ctx context.Context, snaps bak.Snapshots) (bak.BlobSet, error) {
	used := bak.BlobSet{}
	var walk func(id bak.ID) error
	walk = func(id bak.ID) error {
		h := bak.BlobHandle{ID: id, Type: bak.TreeBlob}
		if used.Has(h) {
			return nil
		}
		used.Insert(h)
		t, err := r.LoadTree(ctx, id)
		if err != nil {
			return err
		}
		for _, n := range t.Nodes {
			for _, c := range n.Content {
				used.Insert(bak.BlobHandle{ID: c, Type: bak.DataBlob})
			}
			if n.Subtree != nil {
				if err := walk(*n.Subtree); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, sn := range snaps {
		if err := walk(sn.Tree); err != nil {
			return nil, fmt.Errorf("snapshot %s: %w", sn.ID().Str(), err)
		}
	}
	return used, nil
}

// PruneStats reports what Prune did.
type PruneStats struct {
	PacksDeleted  int
	PacksRepacked int
	PacksKept     int
	BytesFreed    int64
}

// Prune removes data no snapshot needs. Packs with only unused blobs are
// deleted; packs that are mostly unused are rewritten with just their used
// blobs. The new index is written before anything is deleted, so an
// interrupted prune never loses data.
func (r *Repository) Prune(ctx context.Context, used bak.BlobSet, report func(string)) (PruneStats, error) {
	var st PruneStats
	sizes := map[bak.ID]int64{}
	if err := r.be.List(ctx, backend.PackFile, func(name string, size int64) error {
		if id, err := bak.ParseID(name); err == nil {
			sizes[id] = size
		}
		return nil
	}); err != nil {
		return st, err
	}

	keep, repack, drop := map[bak.ID][]PackedBlob{}, map[bak.ID][]PackedBlob{}, bak.IDSet{}
	for id, blobs := range r.idx.Packs() {
		if _, ok := sizes[id]; !ok {
			for _, b := range blobs {
				if used.Has(b.BlobHandle) {
					return st, fmt.Errorf("pack %s holding needed data is missing from storage; run `backup-code check`", id.Str())
				}
			}
			continue // missing and unused: just leave it out of the new index
		}
		var u, n int64
		for _, b := range blobs {
			if used.Has(b.BlobHandle) {
				u += int64(b.Length)
			} else {
				n += int64(b.Length)
			}
		}
		switch {
		case u == 0:
			drop.Insert(id)
		case n > 0 && (n*4 > u+n || sizes[id] < 1<<20): // >25% waste, or a tiny pack
			repack[id] = blobs
		default:
			keep[id] = blobs
		}
	}
	for id := range sizes { // packs no index knows (interrupted runs)
		if _, ok := r.idx.packs[id]; !ok {
			drop.Insert(id)
		}
	}

	if len(drop) == 0 && len(repack) == 0 {
		st.PacksKept = len(keep)
		return st, nil
	}
	report(fmt.Sprintf("deleting %d packs, repacking %d, keeping %d", len(drop), len(repack), len(keep)))

	// Copy still-needed blobs out of packs being repacked.
	saved := bak.BlobSet{} // blobs already safe in a kept pack or copied
	for _, blobs := range keep {
		for _, b := range blobs {
			saved.Insert(b.BlobHandle)
		}
	}
	for id, blobs := range repack {
		data, err := r.be.Load(ctx, backend.Handle{Type: backend.PackFile, Name: id.String()}, 0, 0)
		if err != nil {
			return st, err
		}
		for _, b := range blobs {
			if !used.Has(b.BlobHandle) || saved.Has(b.BlobHandle) {
				continue
			}
			if uint64(b.Offset)+uint64(b.Length) > uint64(len(data)) {
				return st, fmt.Errorf("pack %s is shorter than the index says; run `backup-code check`", id.Str())
			}
			plain, err := r.decodeBlob(b, data[b.Offset:b.Offset+b.Length])
			if err != nil {
				return st, err
			}
			if _, err := r.saveBlob(ctx, b.BlobHandle, plain, true); err != nil {
				return st, err
			}
			saved.Insert(b.BlobHandle)
		}
	}
	newPacks, err := r.flushPacks(ctx)
	if err != nil {
		return st, err
	}

	// Write the complete new index, then delete the old index files.
	final := map[bak.ID][]PackedBlob{}
	for id, b := range keep {
		final[id] = b
	}
	for id, b := range newPacks {
		final[id] = b
	}
	written := bak.IDSet{}
	for _, f := range toFiles(final) {
		id, err := r.SaveUnpacked(ctx, backend.IndexFile, f)
		if err != nil {
			return st, err
		}
		written.Insert(id)
	}
	old, err := r.List(ctx, backend.IndexFile)
	if err != nil {
		return st, err
	}
	for _, id := range old {
		if !written.Has(id) {
			if err := r.be.Remove(ctx, backend.Handle{Type: backend.IndexFile, Name: id.String()}); err != nil {
				return st, err
			}
		}
	}

	// Now the packs are unreferenced and safe to delete.
	for id := range repack {
		drop.Insert(id)
	}
	for id := range drop {
		if err := r.be.Remove(ctx, backend.Handle{Type: backend.PackFile, Name: id.String()}); err != nil {
			return st, err
		}
		st.BytesFreed += sizes[id]
	}
	for id := range newPacks {
		st.BytesFreed -= sizes[id]
	}

	r.idx = newIndex()
	for _, blobs := range final {
		r.idx.addPack(blobs)
	}
	r.idx.files = written
	st.PacksDeleted = len(drop) - len(repack)
	st.PacksRepacked = len(repack)
	st.PacksKept = len(final)
	return st, nil
}

// flushPacks uploads open packers and returns the packs written this session
// without writing an index file for them.
func (r *Repository) flushPacks(ctx context.Context) (map[bak.ID][]PackedBlob, error) {
	r.mu.Lock()
	open := r.packers
	r.packers = map[bak.BlobType]*packer{}
	r.mu.Unlock()
	for _, p := range open {
		if p != nil && len(p.blobs) > 0 {
			r.upload(ctx, p)
		}
	}
	if err := r.uploads.Wait(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	packs := r.newPacks
	r.newPacks = map[bak.ID][]PackedBlob{}
	return packs, nil
}
