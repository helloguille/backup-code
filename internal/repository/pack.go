package repository

import (
	"encoding/binary"
	"fmt"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/crypto"
)

// A pack file is a sequence of independently encrypted blobs followed by an
// encrypted header listing them and the header's length (uint32, little endian):
//
//	[blob 1][blob 2]…[blob n][encrypted header][header length]
//
// Header entries are fixed-size: type (1) | stored length (4) | raw length (4) | id (32).
// The index makes the header redundant, but it lets a lost index be rebuilt
// and lets `check --read-data` cross-check both.

const (
	headerEntrySize = 1 + 4 + 4 + 32
	// TargetPackSize is the size at which a pack is closed and uploaded.
	TargetPackSize = 16 << 20
)

// PackedBlob is where one blob lives.
type PackedBlob struct {
	bak.BlobHandle
	Pack   bak.ID
	Offset uint32
	Length uint32 // stored (encrypted) length
	RawLen uint32 // plaintext length
}

// packer collects blobs of one type into a pack file in memory.
type packer struct {
	buf   []byte
	blobs []PackedBlob
}

func (p *packer) add(h bak.BlobHandle, stored []byte, rawLen int) {
	p.blobs = append(p.blobs, PackedBlob{BlobHandle: h, Offset: uint32(len(p.buf)), Length: uint32(len(stored)), RawLen: uint32(rawLen)})
	p.buf = append(p.buf, stored...)
}

func (p *packer) size() int { return len(p.buf) }

// finish appends the header and returns the pack bytes and its ID.
func (p *packer) finish(key *crypto.Key) ([]byte, bak.ID, []PackedBlob) {
	hdr := make([]byte, 0, len(p.blobs)*headerEntrySize)
	for _, b := range p.blobs {
		hdr = append(hdr, byte(b.Type))
		hdr = binary.LittleEndian.AppendUint32(hdr, b.Length)
		hdr = binary.LittleEndian.AppendUint32(hdr, b.RawLen)
		hdr = append(hdr, b.ID[:]...)
	}
	enc := key.Seal(hdr, []byte("bak pack header"))
	data := append(p.buf, enc...)
	data = binary.LittleEndian.AppendUint32(data, uint32(len(enc)))
	id := bak.Hash(data)
	for i := range p.blobs {
		p.blobs[i].Pack = id
	}
	return data, id, p.blobs
}

// parsePackHeader reads the blob list from a complete pack.
func parsePackHeader(key *crypto.Key, id bak.ID, data []byte) ([]PackedBlob, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("pack %s: too short", id.Str())
	}
	hl := int(binary.LittleEndian.Uint32(data[len(data)-4:]))
	if hl+4 > len(data) {
		return nil, fmt.Errorf("pack %s: bad header length", id.Str())
	}
	hdr, err := key.Open(data[len(data)-4-hl:len(data)-4], []byte("bak pack header"))
	if err != nil {
		return nil, fmt.Errorf("pack %s header: %w", id.Str(), err)
	}
	if len(hdr)%headerEntrySize != 0 {
		return nil, fmt.Errorf("pack %s: malformed header", id.Str())
	}
	var out []PackedBlob
	var off uint32
	for i := 0; i < len(hdr); i += headerEntrySize {
		e := hdr[i : i+headerEntrySize]
		b := PackedBlob{Pack: id, Offset: off}
		b.Type = bak.BlobType(e[0])
		b.Length = binary.LittleEndian.Uint32(e[1:5])
		b.RawLen = binary.LittleEndian.Uint32(e[5:9])
		copy(b.ID[:], e[9:41])
		off += b.Length
		out = append(out, b)
	}
	if int(off) != len(data)-4-hl {
		return nil, fmt.Errorf("pack %s: header does not match content", id.Str())
	}
	return out, nil
}

// ReadPackHeader parses the header of a complete pack (for the checker).
func ReadPackHeader(r *Repository, id bak.ID, data []byte) ([]PackedBlob, error) {
	return parsePackHeader(r.key, id, data)
}

// DecodePackedBlob decrypts and verifies a blob cut out of a pack.
func DecodePackedBlob(r *Repository, b PackedBlob, stored []byte) ([]byte, error) {
	return r.decodeBlob(b, stored)
}
