// Package repository implements the encrypted, deduplicated store on top of a
// backend: content-defined chunks become blobs, blobs are packed into pack
// files, and an index remembers where each blob lives.
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/restic/chunker"
	"golang.org/x/sync/errgroup"

	"github.com/helloguille/backup-code/internal/backend"
	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/crypto"
)

// Config is the repository's own config file (encrypted).
type Config struct {
	Version           int         `json:"version"`
	ID                string      `json:"id"`
	ChunkerPolynomial chunker.Pol `json:"chunker_polynomial"`
}

// keyFile is stored in keys/<id>; only its data field is encrypted.
type keyFile struct {
	Created  time.Time       `json:"created"`
	Hostname string          `json:"hostname"`
	Username string          `json:"username"`
	Key      *crypto.Wrapped `json:"key"`
}

// ErrWrongPassword is returned when no key file opens with the password.
var ErrWrongPassword = errors.New("wrong password, or no key in this repository")

// Repository is an open repository.
type Repository struct {
	be     backend.Backend
	key    *crypto.Key
	cfg    Config
	idx    *Index
	parall int

	mu       sync.Mutex
	pending  bak.BlobSet // saved into an open packer, not yet uploaded
	packers  map[bak.BlobType]*packer
	newPacks map[bak.ID][]PackedBlob // uploaded this session, not yet in an index file
	uploads  errgroup.Group

	BlobsAdded atomic.Int64
	BytesAdded atomic.Int64 // stored bytes, after compression and encryption
}

var (
	zenc, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	zdec, _ = zstd.NewReader(nil)
)

func newRepo(be backend.Backend, key *crypto.Key, parallel int) *Repository {
	if parallel <= 0 {
		parallel = 8
	}
	r := &Repository{be: be, key: key, idx: newIndex(), parall: parallel,
		pending: bak.BlobSet{}, packers: map[bak.BlobType]*packer{}, newPacks: map[bak.ID][]PackedBlob{}}
	r.uploads.SetLimit(parallel)
	return r
}

// Init creates a new repository in an empty backend.
func Init(ctx context.Context, be backend.Backend, password string) (*Repository, error) {
	exists := false
	_ = be.List(ctx, backend.ConfigFile, func(string, int64) error { exists = true; return nil })
	if exists {
		return nil, fmt.Errorf("%s already holds a repository", be.Location())
	}
	pol, err := chunker.RandomPolynomial()
	if err != nil {
		return nil, err
	}
	r := newRepo(be, crypto.NewRandomKey(), 0)
	r.cfg = Config{Version: 1, ID: bak.Hash([]byte(time.Now().String() + be.Location())).String(), ChunkerPolynomial: pol}
	if err := r.AddKey(ctx, password); err != nil {
		return nil, err
	}
	data, _ := json.Marshal(r.cfg)
	if err := be.Save(ctx, backend.Handle{Type: backend.ConfigFile}, r.seal(data, "config")); err != nil {
		return nil, err
	}
	return r, nil
}

// AddKey stores another key file that opens the repository with password.
func (r *Repository) AddKey(ctx context.Context, password string) error {
	w, err := crypto.Wrap(r.key, password, crypto.DefaultKDF)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	kf := keyFile{Created: time.Now(), Hostname: host, Key: w}
	if u, err := user.Current(); err == nil {
		kf.Username = u.Username
	}
	data, _ := json.MarshalIndent(kf, "", "  ")
	return r.be.Save(ctx, backend.Handle{Type: backend.KeyFile, Name: bak.Hash(data).String()}, data)
}

// ErrNotRepository means the place holds no backup-code repository yet.
var ErrNotRepository = errors.New("not a backup-code repository (run `backup-code init`)")

// Open unlocks an existing repository.
func Open(ctx context.Context, be backend.Backend, password string, parallel int) (*Repository, error) {
	var names []string
	if err := be.List(ctx, backend.KeyFile, func(n string, _ int64) error { names = append(names, n); return nil }); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: %w", be.Location(), ErrNotRepository)
	}
	var key *crypto.Key
	for _, n := range names {
		data, err := be.Load(ctx, backend.Handle{Type: backend.KeyFile, Name: n}, 0, 0)
		if err != nil {
			return nil, err
		}
		var kf keyFile
		if err := json.Unmarshal(data, &kf); err != nil || kf.Key == nil {
			continue
		}
		if k, err := kf.Key.Unwrap(password); err == nil {
			key = k
			break
		}
	}
	if key == nil {
		return nil, ErrWrongPassword
	}
	r := newRepo(be, key, parallel)
	data, err := be.Load(ctx, backend.Handle{Type: backend.ConfigFile}, 0, 0)
	if err != nil {
		return nil, err
	}
	plain, err := r.open(data, "config")
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return r, json.Unmarshal(plain, &r.cfg)
}

func (r *Repository) Backend() backend.Backend { return r.be }
func (r *Repository) Config() Config           { return r.cfg }
func (r *Repository) Index() *Index            { return r.idx }
func (r *Repository) Key() *crypto.Key         { return r.key }
func (r *Repository) Close() error             { return r.be.Close() }

// LoadIndex reads every index file.
func (r *Repository) LoadIndex(ctx context.Context) error {
	ids, err := r.List(ctx, backend.IndexFile)
	if err != nil {
		return err
	}
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(r.parall)
	for _, id := range ids {
		g.Go(func() error {
			var f indexFile
			if err := r.LoadUnpacked(ctx, backend.IndexFile, id, &f); err != nil {
				return fmt.Errorf("index %s: %w", id.Str(), err)
			}
			r.idx.merge(&f)
			r.idx.mu.Lock()
			r.idx.files.Insert(id)
			r.idx.mu.Unlock()
			return nil
		})
	}
	return g.Wait()
}

// List returns the IDs of every file of type t.
func (r *Repository) List(ctx context.Context, t backend.FileType) ([]bak.ID, error) {
	var ids []bak.ID
	err := r.be.List(ctx, t, func(name string, _ int64) error {
		if id, err := bak.ParseID(name); err == nil {
			ids = append(ids, id)
		}
		return nil
	})
	return ids, err
}

// ---- blobs ----

// encode compresses (when it helps) and encrypts, binding the result to ad.
func (r *Repository) encode(plain, ad []byte) []byte {
	payload := append([]byte{0}, plain...)
	if len(plain) > 64 {
		if c := zenc.EncodeAll(plain, []byte{1}); len(c) < len(payload) {
			payload = c
		}
	}
	return r.key.Seal(payload, ad)
}

func (r *Repository) decode(stored, ad []byte) ([]byte, error) {
	payload, err := r.key.Open(stored, ad)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, errors.New("empty payload")
	}
	switch payload[0] {
	case 0:
		return payload[1:], nil
	case 1:
		return zdec.DecodeAll(payload[1:], nil)
	}
	return nil, fmt.Errorf("unknown compression %d", payload[0])
}

func (r *Repository) seal(plain []byte, ad string) []byte { return r.encode(plain, []byte(ad)) }
func (r *Repository) open(stored []byte, ad string) ([]byte, error) {
	return r.decode(stored, []byte(ad))
}

// SaveBlob stores plain as a blob unless it already exists. It is safe for
// concurrent use; packs upload in the background until Flush.
func (r *Repository) SaveBlob(ctx context.Context, t bak.BlobType, plain []byte) (bak.ID, bool, error) {
	id := r.key.BlobID(plain)
	added, err := r.saveBlob(ctx, bak.BlobHandle{ID: id, Type: t}, plain, false)
	return id, added, err
}

func (r *Repository) saveBlob(ctx context.Context, h bak.BlobHandle, plain []byte, force bool) (bool, error) {
	r.mu.Lock()
	if r.pending.Has(h) || (!force && r.idx.Has(h)) {
		r.mu.Unlock()
		return false, nil
	}
	r.pending.Insert(h)
	r.mu.Unlock()

	stored := r.encode(plain, h.ID[:])

	r.mu.Lock()
	p := r.packers[h.Type]
	if p == nil {
		p = &packer{}
		r.packers[h.Type] = p
	}
	p.add(h, stored, len(plain))
	var full *packer
	if p.size() >= TargetPackSize {
		full, r.packers[h.Type] = p, nil
	}
	r.mu.Unlock()

	r.BlobsAdded.Add(1)
	r.BytesAdded.Add(int64(len(stored)))
	if full != nil {
		r.upload(ctx, full)
	}
	return true, ctx.Err()
}

func (r *Repository) upload(ctx context.Context, p *packer) {
	r.uploads.Go(func() error {
		data, id, blobs := p.finish(r.key)
		if err := r.saveWithRetry(ctx, backend.Handle{Type: backend.PackFile, Name: id.String()}, data); err != nil {
			return fmt.Errorf("uploading pack: %w", err)
		}
		r.idx.addPack(blobs)
		r.mu.Lock()
		r.newPacks[id] = blobs
		for _, b := range blobs {
			delete(r.pending, b.BlobHandle)
		}
		r.mu.Unlock()
		return nil
	})
}

func (r *Repository) saveWithRetry(ctx context.Context, h backend.Handle, data []byte) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * time.Second):
			}
		}
		if err = r.be.Save(ctx, h, data); err == nil {
			return nil
		}
	}
	return err
}

// Flush uploads open packs and writes an index file for everything uploaded
// since the last Flush. Call it before saving a snapshot that refers to new blobs.
func (r *Repository) Flush(ctx context.Context) error {
	packs, err := r.flushPacks(ctx)
	if err != nil {
		return err
	}
	for _, f := range toFiles(packs) {
		if _, err := r.SaveUnpacked(ctx, backend.IndexFile, f); err != nil {
			return err
		}
	}
	return nil
}

// LoadBlob reads, decrypts and verifies one blob.
func (r *Repository) LoadBlob(ctx context.Context, t bak.BlobType, id bak.ID) ([]byte, error) {
	pb, ok := r.idx.Lookup(bak.BlobHandle{ID: id, Type: t})
	if !ok {
		return nil, fmt.Errorf("%s blob %s not in index", t, id.Str())
	}
	stored, err := r.be.Load(ctx, backend.Handle{Type: backend.PackFile, Name: pb.Pack.String()}, int(pb.Length), int64(pb.Offset))
	if err != nil {
		return nil, err
	}
	return r.decodeBlob(pb, stored)
}

func (r *Repository) decodeBlob(pb PackedBlob, stored []byte) ([]byte, error) {
	plain, err := r.decode(stored, pb.ID[:])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pb.BlobHandle, err)
	}
	if r.key.BlobID(plain) != pb.ID {
		return nil, fmt.Errorf("%s: content does not match its id", pb.BlobHandle)
	}
	return plain, nil
}

// ---- trees ----

// SaveTree stores a directory listing.
func (r *Repository) SaveTree(ctx context.Context, t *bak.Tree) (bak.ID, error) {
	t.Sort()
	data, err := json.Marshal(t)
	if err != nil {
		return bak.ID{}, err
	}
	id, _, err := r.SaveBlob(ctx, bak.TreeBlob, data)
	return id, err
}

// LoadTree reads a directory listing.
func (r *Repository) LoadTree(ctx context.Context, id bak.ID) (*bak.Tree, error) {
	data, err := r.LoadBlob(ctx, bak.TreeBlob, id)
	if err != nil {
		return nil, err
	}
	t := &bak.Tree{}
	return t, json.Unmarshal(data, t)
}

// ---- unpacked files: snapshots, index ----

// SaveUnpacked encrypts v as JSON into its own file named by the hash of its bytes.
func (r *Repository) SaveUnpacked(ctx context.Context, t backend.FileType, v any) (bak.ID, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return bak.ID{}, err
	}
	stored := r.seal(plain, t.String())
	id := bak.Hash(stored)
	return id, r.saveWithRetry(ctx, backend.Handle{Type: t, Name: id.String()}, stored)
}

// LoadUnpacked reads a file written by SaveUnpacked and checks its hash.
func (r *Repository) LoadUnpacked(ctx context.Context, t backend.FileType, id bak.ID, v any) error {
	stored, err := r.be.Load(ctx, backend.Handle{Type: t, Name: id.String()}, 0, 0)
	if err != nil {
		return err
	}
	if bak.Hash(stored) != id {
		return fmt.Errorf("%s %s: content does not match its name", t, id.Str())
	}
	plain, err := r.open(stored, t.String())
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// SaveSnapshot writes a snapshot and sets its ID.
func (r *Repository) SaveSnapshot(ctx context.Context, sn *bak.Snapshot) error {
	id, err := r.SaveUnpacked(ctx, backend.SnapshotFile, sn)
	sn.SetID(id)
	return err
}

// Snapshots loads every snapshot, newest first.
func (r *Repository) Snapshots(ctx context.Context) (bak.Snapshots, error) {
	ids, err := r.List(ctx, backend.SnapshotFile)
	if err != nil {
		return nil, err
	}
	out := make(bak.Snapshots, len(ids))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(r.parall)
	for i, id := range ids {
		g.Go(func() error {
			sn := &bak.Snapshot{}
			if err := r.LoadUnpacked(ctx, backend.SnapshotFile, id, sn); err != nil {
				return fmt.Errorf("snapshot %s: %w", id.Str(), err)
			}
			sn.SetID(id)
			out[i] = sn
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	out.SortNewestFirst()
	return out, nil
}

// RemoveSnapshot deletes a snapshot file (its data stays until prune).
func (r *Repository) RemoveSnapshot(ctx context.Context, id bak.ID) error {
	return r.be.Remove(ctx, backend.Handle{Type: backend.SnapshotFile, Name: id.String()})
}

// Chunker returns a content-defined chunker using this repository's polynomial.
func (r *Repository) Chunker() *chunker.Chunker {
	return chunker.New(nil, r.cfg.ChunkerPolynomial)
}
