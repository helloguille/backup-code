// Package crypto provides authenticated encryption and key derivation.
//
//   - XChaCha20-Poly1305 (golang.org/x/crypto) encrypts every stored object;
//     the random 24-byte nonce is prepended to the ciphertext.
//   - Argon2id derives a key from the password, which unwraps the master key.
//   - Keyed BLAKE3 (zeebo/blake3) names blobs, so storage never sees plain
//     content hashes.
package crypto

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/zeebo/blake3"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"

	"github.com/helloguille/backup-code/internal/bak"
)

// ErrUnauthenticated means a ciphertext was modified or the key is wrong.
var ErrUnauthenticated = errors.New("ciphertext verification failed (wrong password or corrupted data)")

// Overhead is the number of bytes encryption adds.
const Overhead = chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead

// Key is a repository master key.
type Key struct {
	Encrypt [32]byte `json:"encrypt"`
	ID      [32]byte `json:"id"` // keys the BLAKE3 hash that names blobs
}

// NewRandomKey makes a fresh master key.
func NewRandomKey() *Key {
	k := &Key{}
	mustRand(k.Encrypt[:])
	mustRand(k.ID[:])
	return k
}

// Seal encrypts plaintext. ad (associated data) is authenticated but not
// stored, binding a ciphertext to where it belongs.
func (k *Key) Seal(plaintext, ad []byte) []byte {
	aead, err := chacha20poly1305.NewX(k.Encrypt[:])
	if err != nil {
		panic(err)
	}
	out := make([]byte, chacha20poly1305.NonceSizeX, chacha20poly1305.NonceSizeX+len(plaintext)+chacha20poly1305.Overhead)
	mustRand(out)
	return aead.Seal(out, out, plaintext, ad)
}

// Open decrypts and authenticates a ciphertext made by Seal.
func (k *Key) Open(ciphertext, ad []byte) ([]byte, error) {
	if len(ciphertext) < Overhead {
		return nil, ErrUnauthenticated
	}
	aead, err := chacha20poly1305.NewX(k.Encrypt[:])
	if err != nil {
		return nil, err
	}
	nonce, ct := ciphertext[:chacha20poly1305.NonceSizeX], ciphertext[chacha20poly1305.NonceSizeX:]
	pt, err := aead.Open(nil, nonce, ct, ad)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	return pt, nil
}

// BlobID is the keyed hash naming a blob's plaintext.
func (k *Key) BlobID(plaintext []byte) bak.ID {
	h, err := blake3.NewKeyed(k.ID[:])
	if err != nil {
		panic(err)
	}
	_, _ = h.Write(plaintext)
	var id bak.ID
	copy(id[:], h.Sum(nil))
	return id
}

// KDFParams are the Argon2id settings stored in each key file.
type KDFParams struct {
	Time    uint32 `json:"t"`
	Memory  uint32 `json:"m"` // KiB
	Threads uint8  `json:"p"`
}

// DefaultKDF costs roughly half a second and 64 MiB on a laptop.
var DefaultKDF = KDFParams{Time: 3, Memory: 64 * 1024, Threads: 4}

// Wrapped is a master key encrypted with a password; this is a key file's body.
type Wrapped struct {
	KDF  string    `json:"kdf"`
	Par  KDFParams `json:"params"`
	Salt []byte    `json:"salt"`
	Data []byte    `json:"data"`
}

// Wrap encrypts the master key with password.
func Wrap(master *Key, password string, p KDFParams) (*Wrapped, error) {
	w := &Wrapped{KDF: "argon2id", Par: p, Salt: make([]byte, 32)}
	mustRand(w.Salt)
	plain, err := json.Marshal(master)
	if err != nil {
		return nil, err
	}
	w.Data = w.userKey(password).Seal(plain, []byte("bak master key"))
	return w, nil
}

// Unwrap recovers the master key; a wrong password gives ErrUnauthenticated.
func (w *Wrapped) Unwrap(password string) (*Key, error) {
	if w.KDF != "argon2id" {
		return nil, fmt.Errorf("unsupported kdf %q", w.KDF)
	}
	// The key file is not encrypted: refuse settings that would crash
	// argon2 (zero) or take all the memory (a forged file).
	if p := w.Par; p.Time < 1 || p.Time > 64 || p.Threads < 1 || p.Memory < 8*uint32(p.Threads) || p.Memory > 4<<20 || len(w.Salt) < 8 {
		return nil, fmt.Errorf("key file with unusable argon2id settings (t=%d m=%d p=%d)", p.Time, p.Memory, p.Threads)
	}
	plain, err := w.userKey(password).Open(w.Data, []byte("bak master key"))
	if err != nil {
		return nil, err
	}
	k := &Key{}
	return k, json.Unmarshal(plain, k)
}

func (w *Wrapped) userKey(password string) *Key {
	k := &Key{}
	copy(k.Encrypt[:], argon2.IDKey([]byte(password), w.Salt, w.Par.Time, w.Par.Memory, w.Par.Threads, 32))
	return k
}

func mustRand(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
}
