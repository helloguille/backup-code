// Package local stores a repository in a folder (an external SSD, a NAS mount…).
package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/helloguille/backup-code/internal/backend"
)

type Local struct{ root string }

// Open returns a backend rooted at dir. The folder must exist unless create is set,
// so an unmounted disk is an error rather than a backup to the internal drive.
func Open(dir string, create bool) (*Local, error) {
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("local storage %s is not available (is the disk mounted?): %w", dir, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("local storage %s is not a folder", dir)
	}
	return &Local{root: dir}, nil
}

func (b *Local) Location() string { return "local:" + b.root }

func (b *Local) filename(h backend.Handle) string {
	return filepath.Join(b.root, filepath.FromSlash(h.Path()))
}

func (b *Local) Save(_ context.Context, h backend.Handle, data []byte) error {
	name := b.filename(h)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o400); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

func (b *Local) Load(_ context.Context, h backend.Handle, length int, offset int64) ([]byte, error) {
	f, err := os.Open(b.filename(h))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", h, backend.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if length == 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, err
		}
		return io.ReadAll(f)
	}
	buf := make([]byte, length)
	_, err = f.ReadAt(buf, offset)
	return buf, err
}

func (b *Local) Remove(_ context.Context, h backend.Handle) error {
	name := b.filename(h)
	_ = os.Chmod(name, 0o600) // files are saved read-only; Windows refuses to delete those
	err := os.Remove(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (b *Local) List(ctx context.Context, t backend.FileType, fn func(string, int64) error) error {
	if t == backend.ConfigFile {
		st, err := os.Stat(b.filename(backend.Handle{Type: t}))
		if err != nil {
			return nil
		}
		return fn("config", st.Size())
	}
	dir := filepath.Join(b.root, backend.Dir(t))
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || d.Name()[0] == '.' {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return fn(d.Name(), info.Size())
	})
	return err
}

func (b *Local) Close() error { return nil }
