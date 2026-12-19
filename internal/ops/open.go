package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/repository"
)

// OpenFor opens the repository a set uses on a storage: the password one,
// or with open the no-password one next to it. With create, a missing
// no-password repository is made (it needs no `backup-code init`).
func OpenFor(ctx context.Context, c *cfg.Config, name string, open, create bool) (*repository.Repository, error) {
	if !open {
		return Open(ctx, c, name)
	}
	st, err := storage(c, name)
	if err != nil {
		return nil, err
	}
	ost := st.OpenVariant()
	if ost.IsFolder() && !create {
		dir, err := LocalPath(ost)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(dir); err != nil {
			return nil, fmt.Errorf("%s: %w", dir, repository.ErrNotRepository)
		}
	}
	be, err := OpenBackend(ctx, c, name, ost, create)
	if err != nil {
		return nil, err
	}
	repo, err := repository.Open(ctx, be, cfg.OpenKey, parallel(st))
	if errors.Is(err, repository.ErrNotRepository) && create {
		if _, err = repository.Init(ctx, be, cfg.OpenKey); err == nil {
			repo, err = repository.Open(ctx, be, cfg.OpenKey, parallel(st))
		}
	}
	if err != nil {
		be.Close()
		return nil, fmt.Errorf("%s (no password): %w", name, err)
	}
	if err := repo.LoadIndex(ctx); err != nil {
		repo.Close()
		return nil, err
	}
	return repo, nil
}

// OpenSnapshot opens the repository that holds sn.
func OpenSnapshot(ctx context.Context, c *cfg.Config, name string, sn *bak.Snapshot) (*repository.Repository, error) {
	return OpenFor(ctx, c, name, sn.Open, false)
}

// uses reports whether any set backs up to the storage with (open) or
// without a password.
func uses(c *cfg.Config, name string, open bool) bool {
	for _, p := range c.Pairs() {
		if p.Storage == name && c.Storages[name].Open() == open {
			return true
		}
	}
	return false
}

// Repo is one of the (at most two) repositories on a storage.
type Repo struct {
	Open bool
	*repository.Repository
}

// Repos opens the repositories on a storage that exist or that a set uses:
// the password one when a set uses it or its password is known, the
// no-password one when a set uses it or it is there. The caller closes them.
func Repos(ctx context.Context, c *cfg.Config, name string) ([]Repo, error) {
	var out []Repo
	closeAll := func() { closeRepos(out) }
	if uses(c, name, false) || cfg.HasPassword(name) || !uses(c, name, true) {
		repo, err := Open(ctx, c, name)
		switch {
		case err == nil:
			out = append(out, Repo{false, repo})
		case uses(c, name, false) || !uses(c, name, true):
			closeAll()
			return nil, err
		}
	}
	repo, err := OpenFor(ctx, c, name, true, false)
	switch {
	case err == nil:
		out = append(out, Repo{true, repo})
	case uses(c, name, true) && !errors.Is(err, repository.ErrNotRepository):
		closeAll()
		return nil, err
	}
	return out, nil
}

func closeRepos(repos []Repo) {
	for _, r := range repos {
		r.Close()
	}
}

// Snapshots lists every snapshot on a storage, from both repositories,
// newest first; each says which repository it is in (Snapshot.Open).
func Snapshots(ctx context.Context, c *cfg.Config, name string) (bak.Snapshots, error) {
	repos, err := Repos(ctx, c, name)
	if err != nil {
		return nil, err
	}
	var all bak.Snapshots
	for _, r := range repos {
		list, err := r.Snapshots(ctx)
		r.Close()
		if err != nil {
			return nil, err
		}
		for _, sn := range list {
			sn.Open = r.Open
		}
		all = append(all, list...)
	}
	all.SortNewestFirst()
	return all, nil
}

// Initialised reports whether a storage is set up: without a password,
// or with one this computer knows.
func Initialised(c *cfg.Config, name string) bool {
	return c.Storages[name].Open() || cfg.HasPassword(name)
}

// OpenRef finds a snapshot ("latest", "latest~N" within set, or an ID
// prefix) among both repositories of a storage and opens the one that
// holds it. The caller closes the repository.
func OpenRef(ctx context.Context, c *cfg.Config, name, set, ref string) (*repository.Repository, *bak.Snapshot, bak.Snapshots, error) {
	snaps, err := Snapshots(ctx, c, name)
	if err != nil {
		return nil, nil, nil, err
	}
	sn, err := FindSnapshot(snaps, set, ref)
	if err != nil {
		return nil, nil, nil, err
	}
	repo, err := OpenSnapshot(ctx, c, name, sn)
	return repo, sn, snaps, err
}

// OpenPair opens the repository holding both snapshots, for a diff.
func OpenPair(ctx context.Context, c *cfg.Config, name string, a, b *bak.Snapshot) (*repository.Repository, error) {
	if a.Open != b.Open {
		return nil, fmt.Errorf("%s is %s and %s is %s: compare snapshots of one kind (backup-code migrate moves the older ones)",
			a.ID().Str(), kindWord(a.Open), b.ID().Str(), kindWord(b.Open))
	}
	return OpenSnapshot(ctx, c, name, a)
}

// InitOpen sets a storage up without a password, unless a set that goes
// there requires encryption. The caller records it (RecordEncrypted).
func InitOpen(ctx context.Context, c *cfg.Config, name string) (string, error) {
	if sets := RequireEncrypted(c, name); len(sets) > 0 {
		return "", fmt.Errorf("storage %s has to be encrypted: set %s requires it", name, strings.Join(sets, ", "))
	}
	repo, err := OpenFor(ctx, c, name, true, true)
	if err != nil {
		return "", err
	}
	defer repo.Close()
	no := false
	c.Storages[name].Encrypted = &no
	return repo.Backend().Location(), nil
}

// RequireEncrypted lists the sets going to a storage that require encryption.
func RequireEncrypted(c *cfg.Config, name string) []string {
	var out []string
	for _, p := range c.Pairs() {
		if p.Storage == name && c.Sets[p.Set].RequiresEncrypted {
			out = append(out, p.Set)
		}
	}
	return out
}

// RecordEncrypted writes how a storage was set up into the config.
func RecordEncrypted(name string, encrypted bool) error {
	c, err := cfg.Load()
	if err != nil {
		return err
	}
	st := c.Storages[name]
	if st == nil {
		return fmt.Errorf("no storage called %q", name)
	}
	if st.Encrypted != nil && *st.Encrypted == encrypted {
		return nil
	}
	st.Encrypted = &encrypted
	return cfg.Save(c)
}

// Setup says how a storage is set up: "password", "none", or not yet ("").
// The config says it; a storage with a known password was set up before
// the config did (see Tidy). Not encrypted is never assumed: only the
// user's choice says it.
func Setup(c *cfg.Config, name string) string {
	st := c.Storages[name]
	switch {
	case st == nil:
		return ""
	case st.Encrypted != nil && *st.Encrypted:
		return "password"
	case st.Encrypted != nil:
		return "none"
	case cfg.HasPassword(name):
		return "password"
	}
	return ""
}
