// Package checker verifies a repository, in three levels of depth:
//
//  1. Structure: every index entry points at a pack that exists, every
//     snapshot's trees load and decrypt, and every blob they reference is indexed.
//  2. Data (ReadData): downloads a share of the packs, checks each pack's name
//     against its content hash, decrypts every blob and checks its ID, and
//     compares the pack header with the index.
//  3. Compare: restores random files of the newest snapshot of each set into
//     memory and compares them byte for byte with the files on disk that have
//     not changed since — an end-to-end test that the backup really restores.
package checker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"sort"
	"strings"

	"github.com/helloguille/backup-code/internal/backend"
	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/repository"
)

// Options choose how deep to check.
type Options struct {
	ReadDataPercent float64 // 0..100 share of packs to download and verify
	CompareFiles    int     // files per set to compare against local disk
	Report          func(string)
}

// Result is a check's outcome. Errors mean damage; warnings mean waste or noise.
type Result struct {
	Snapshots     int      `json:"snapshots"`
	Trees         int      `json:"trees"`
	Blobs         int      `json:"blobs"`
	Packs         int      `json:"packs"`
	PacksRead     int      `json:"packs_read"`
	BytesRead     int64    `json:"bytes_read"`
	FilesCompared int      `json:"files_compared"`
	Errors        []string `json:"errors,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

func (r *Result) OK() bool { return len(r.Errors) == 0 }

// Merge adds another repository's result (a storage holds up to two).
func (r *Result) Merge(o *Result) {
	r.Snapshots += o.Snapshots
	r.Trees += o.Trees
	r.Blobs += o.Blobs
	r.Packs += o.Packs
	r.PacksRead += o.PacksRead
	r.BytesRead += o.BytesRead
	r.FilesCompared += o.FilesCompared
	r.Errors = append(r.Errors, o.Errors...)
	r.Warnings = append(r.Warnings, o.Warnings...)
}

func (r *Result) errorf(f string, a ...any) {
	if len(r.Errors) < 100 {
		r.Errors = append(r.Errors, fmt.Sprintf(f, a...))
	}
}

func (r *Result) warnf(f string, a ...any) {
	if len(r.Warnings) < 100 {
		r.Warnings = append(r.Warnings, fmt.Sprintf(f, a...))
	}
}

// Summary is one line for status displays.
func (r *Result) Summary() string {
	s := fmt.Sprintf("%d snapshots, %d trees, %d packs", r.Snapshots, r.Trees, r.Packs)
	if r.PacksRead > 0 {
		s += fmt.Sprintf(", %d packs read", r.PacksRead)
	}
	if r.FilesCompared > 0 {
		s += fmt.Sprintf(", %d files compared", r.FilesCompared)
	}
	if len(r.Errors) > 0 {
		return fmt.Sprintf("%d ERRORS: %s; first: %s", len(r.Errors), s, r.Errors[0])
	}
	return "ok: " + s
}

// Check runs the checks on an open repository whose index is loaded.
func Check(ctx context.Context, repo *repository.Repository, opt Options) (*Result, error) {
	report := opt.Report
	if report == nil {
		report = func(string) {}
	}
	res := &Result{}

	// 1. Packs in the index vs packs in storage.
	report("listing packs")
	stored := map[bak.ID]int64{}
	if err := repo.Backend().List(ctx, backend.PackFile, func(name string, size int64) error {
		id, err := bak.ParseID(name)
		if err != nil {
			res.warnf("unexpected file data/%s", name)
			return nil
		}
		stored[id] = size
		return nil
	}); err != nil {
		return nil, err
	}
	packs := repo.Index().Packs()
	res.Packs = len(packs)
	for id := range packs {
		if _, ok := stored[id]; !ok {
			res.errorf("pack %s is in the index but missing from storage", id.Str())
		}
	}
	for id := range stored {
		if _, ok := packs[id]; !ok {
			res.warnf("pack %s is not in the index (left by an interrupted run; prune removes it)", id.Str())
		}
	}

	// 2. Snapshots and trees.
	report("checking snapshots and trees")
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		res.errorf("%v", err)
	}
	res.Snapshots = len(snaps)
	seen := bak.IDSet{}
	var walk func(id bak.ID, path string)
	walk = func(id bak.ID, path string) {
		if seen.Has(id) || ctx.Err() != nil {
			return
		}
		seen.Insert(id)
		res.Trees++
		t, err := repo.LoadTree(ctx, id)
		if err != nil {
			res.errorf("tree %s (%s): %v", id.Str(), path, err)
			return
		}
		for _, n := range t.Nodes {
			for _, c := range n.Content {
				res.Blobs++
				if !repo.Index().Has(bak.BlobHandle{ID: c, Type: bak.DataBlob}) {
					res.errorf("%s/%s: data blob %s missing", path, n.Name, c.Str())
				}
			}
			if n.Type == bak.NodeDir {
				if n.Subtree == nil {
					res.errorf("%s/%s: folder without tree", path, n.Name)
					continue
				}
				walk(*n.Subtree, path+"/"+n.Name)
			}
		}
	}
	for _, sn := range snaps {
		walk(sn.Tree, "")
	}

	// 3. Read data.
	if opt.ReadDataPercent > 0 {
		ids := make([]bak.ID, 0, len(packs))
		for id := range packs {
			if _, ok := stored[id]; ok {
				ids = append(ids, id)
			}
		}
		rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		n := int(float64(len(ids))*opt.ReadDataPercent/100 + 0.999)
		if n > len(ids) {
			n = len(ids)
		}
		for i, id := range ids[:n] {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			report(fmt.Sprintf("reading pack %d/%d", i+1, n))
			checkPack(ctx, repo, id, packs[id], res)
		}
	}

	// 4. Compare with local files.
	if opt.CompareFiles > 0 {
		sets := map[string]bool{}
		for _, sn := range snaps {
			if sets[sn.Set] {
				continue
			}
			sets[sn.Set] = true
			report("comparing files of " + sn.Set)
			compare(ctx, repo, sn, opt.CompareFiles, res)
		}
	}
	sort.Strings(res.Errors)
	return res, ctx.Err()
}

func checkPack(ctx context.Context, repo *repository.Repository, id bak.ID, indexed []repository.PackedBlob, res *Result) {
	data, err := repo.Backend().Load(ctx, backend.Handle{Type: backend.PackFile, Name: id.String()}, 0, 0)
	if err != nil {
		res.errorf("pack %s: %v", id.Str(), err)
		return
	}
	res.PacksRead++
	res.BytesRead += int64(len(data))
	if bak.Hash(data) != id {
		res.errorf("pack %s: content does not match its name (corrupted)", id.Str())
		return
	}
	blobs, err := repository.ReadPackHeader(repo, id, data)
	if err != nil {
		res.errorf("%v", err)
		return
	}
	inHeader := map[bak.BlobHandle]repository.PackedBlob{}
	for _, b := range blobs {
		inHeader[b.BlobHandle] = b
		if _, err := repository.DecodePackedBlob(repo, b, data[b.Offset:b.Offset+b.Length]); err != nil {
			res.errorf("pack %s: %v", id.Str(), err)
		}
	}
	for _, b := range indexed {
		h, ok := inHeader[b.BlobHandle]
		if !ok || h.Offset != b.Offset || h.Length != b.Length {
			res.errorf("pack %s: index entry for %s does not match the pack", id.Str(), b.BlobHandle)
		}
	}
}

// compare restores up to n random unchanged files of sn into memory and
// compares them with the local copies.
func compare(ctx context.Context, repo *repository.Repository, sn *bak.Snapshot, n int, res *Result) {
	type cand struct {
		path string
		node *bak.Node
	}
	var files []cand
	var walk func(id bak.ID, path string)
	walk = func(id bak.ID, path string) {
		t, err := repo.LoadTree(ctx, id)
		if err != nil {
			return
		}
		for _, nd := range t.Nodes {
			p := path + "/" + nd.Name
			switch {
			case nd.Type == bak.NodeFile && nd.Size > 0:
				files = append(files, cand{p, nd})
			case nd.Subtree != nil && len(files) < 200000:
				walk(*nd.Subtree, p)
			}
		}
	}
	walk(sn.Tree, "")
	rand.Shuffle(len(files), func(i, j int) { files[i], files[j] = files[j], files[i] })
	done, skipped := 0, 0
	for _, c := range files {
		if done >= n || ctx.Err() != nil {
			break
		}
		local := bak.LocalPath(c.path) // C:\Users\me on Windows, the same path elsewhere
		fi, err := os.Lstat(local)
		if err != nil || !fi.Mode().IsRegular() || uint64(fi.Size()) != c.node.Size || !fi.ModTime().UTC().Equal(c.node.ModTime) {
			skipped++ // changed or gone since the backup; nothing to compare
			continue
		}
		f, err := os.Open(local)
		if err != nil {
			continue
		}
		ok := true
		for _, id := range c.node.Content {
			want, err := repo.LoadBlob(ctx, bak.DataBlob, id)
			if err != nil {
				res.errorf("%s: %v", c.path, err)
				ok = false
				break
			}
			got := make([]byte, len(want))
			if _, err := io.ReadFull(f, got); err != nil || !bytes.Equal(got, want) {
				res.errorf("%s: restored content differs from the file on disk", c.path)
				ok = false
				break
			}
		}
		f.Close()
		if ok {
			done++
		}
	}
	res.FilesCompared += done
	if done == 0 && len(files) > 0 {
		res.warnf("set %s: no unchanged files to compare (%d changed since %s)", sn.Set, skipped, sn.Time.Format("2006-01-02"))
	}
}

// Problems formats errors and warnings for printing.
func (r *Result) Problems() string {
	var b strings.Builder
	for _, e := range r.Errors {
		b.WriteString("error: " + e + "\n")
	}
	for _, w := range r.Warnings {
		b.WriteString("warning: " + w + "\n")
	}
	return b.String()
}
