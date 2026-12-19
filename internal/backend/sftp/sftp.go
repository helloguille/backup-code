// Package sftp stores a repository on any server reachable over SSH
// (github.com/pkg/sftp). Authentication uses ssh-agent, then the identity file
// or the default ~/.ssh keys; host keys are checked against ~/.ssh/known_hosts.
package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/helloguille/backup-code/internal/backend"
)

type SFTP struct {
	conn   *ssh.Client
	client *sftp.Client
	root   string
	loc    string
}

// Open connects to host ("user@host[:port]") and uses dir as repository root.
// identity is a private key file ("" for the default ~/.ssh keys).
func Open(host, dir, identity string, create bool) (*SFTP, error) {
	usr, addr := splitHost(host)
	home, _ := os.UserHomeDir()
	hostKeys, err := knownhosts.New(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		return nil, fmt.Errorf("sftp: reading known_hosts (connect once with ssh %s first): %w", host, err)
	}
	conf := &ssh.ClientConfig{
		User:            usr,
		Auth:            []ssh.AuthMethod{ssh.PublicKeysCallback(signers(identity))},
		HostKeyCallback: hostKeys,
		Timeout:         20 * time.Second,
	}
	conn, err := ssh.Dial("tcp", addr, conf)
	if err != nil {
		return nil, fmt.Errorf("sftp: connecting to %s: %w", host, err)
	}
	client, err := sftp.NewClient(conn, sftp.UseConcurrentWrites(true))
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("sftp: %w", err)
	}
	b := &SFTP{conn: conn, client: client, root: dir, loc: "sftp:" + host + ":" + dir}
	if create {
		if err := client.MkdirAll(dir); err != nil {
			b.Close()
			return nil, err
		}
	}
	if _, err := client.Stat(dir); err != nil {
		b.Close()
		return nil, fmt.Errorf("sftp: %s: %w", dir, err)
	}
	return b, nil
}

func splitHost(h string) (usr, addr string) {
	usr = ""
	if u, err := user.Current(); err == nil {
		usr = u.Username
		if i := strings.LastIndex(usr, `\`); i >= 0 { // Windows: DOMAIN\user
			usr = usr[i+1:]
		}
	}
	if i := strings.LastIndex(h, "@"); i >= 0 {
		usr, h = h[:i], h[i+1:]
	}
	if _, _, err := net.SplitHostPort(h); err != nil {
		h = net.JoinHostPort(h, "22")
	}
	return usr, h
}

func signers(identity string) func() ([]ssh.Signer, error) {
	return func() ([]ssh.Signer, error) {
		var out []ssh.Signer
		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			if c, err := net.Dial("unix", sock); err == nil {
				if s, err := agent.NewClient(c).Signers(); err == nil {
					out = append(out, s...)
				}
			}
		}
		home, _ := os.UserHomeDir()
		files := []string{filepath.Join(home, ".ssh", "id_ed25519"), filepath.Join(home, ".ssh", "id_rsa"), filepath.Join(home, ".ssh", "id_ecdsa")}
		if identity != "" {
			files = []string{identity}
		}
		for _, f := range files {
			pem, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			if s, err := ssh.ParsePrivateKey(pem); err == nil {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil, errors.New("no ssh keys: start ssh-agent or set identity")
		}
		return out, nil
	}
}

func (b *SFTP) Location() string { return b.loc }

func (b *SFTP) filename(h backend.Handle) string { return path.Join(b.root, h.Path()) }

func (b *SFTP) Save(_ context.Context, h backend.Handle, data []byte) error {
	name := b.filename(h)
	if err := b.client.MkdirAll(path.Dir(name)); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(name), ".tmp-"+path.Base(name))
	f, err := b.client.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = b.client.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = b.client.Remove(tmp)
		return err
	}
	if err := b.client.PosixRename(tmp, name); err != nil {
		// a server without the posix-rename extension: plain rename, which
		// does not replace (files are immutable, so a file there is the same)
		if err2 := b.client.Rename(tmp, name); err2 != nil {
			_ = b.client.Remove(tmp)
			if _, statErr := b.client.Stat(name); statErr == nil {
				return nil
			}
			return err
		}
	}
	return nil
}

func (b *SFTP) Load(_ context.Context, h backend.Handle, length int, offset int64) ([]byte, error) {
	f, err := b.client.Open(b.filename(h))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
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
	n, err := f.ReadAt(buf, offset)
	if err != nil && !(errors.Is(err, io.EOF) && n == length) {
		return nil, err
	}
	return buf, nil
}

func (b *SFTP) Remove(_ context.Context, h backend.Handle) error {
	err := b.client.Remove(b.filename(h))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (b *SFTP) List(ctx context.Context, t backend.FileType, fn func(string, int64) error) error {
	if t == backend.ConfigFile {
		st, err := b.client.Stat(b.filename(backend.Handle{Type: t}))
		if err != nil {
			return nil
		}
		return fn("config", st.Size())
	}
	w := b.client.Walk(path.Join(b.root, backend.Dir(t)))
	for w.Step() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := w.Err(); err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		st := w.Stat()
		if st.IsDir() || strings.HasPrefix(st.Name(), ".") {
			continue
		}
		if err := fn(st.Name(), st.Size()); err != nil {
			return err
		}
	}
	return nil
}

func (b *SFTP) Close() error {
	b.client.Close()
	return b.conn.Close()
}
