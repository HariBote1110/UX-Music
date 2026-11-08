package scanner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"os"

	"github.com/dhowden/tag"
)

// ErrCoverChanged reports that a file no longer holds the cover that was scanned.
var ErrCoverChanged = errors.New("embedded cover changed since scan")

// coverData returns the first embedded picture, but only when it decodes as an image.
func coverData(m tag.Metadata) []byte {
	p := m.Picture()
	if p == nil || len(p.Data) == 0 {
		return nil
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(p.Data)); err != nil {
		return nil
	}
	return p.Data
}

// coverHash returns the SHA-256 of the cover bytes, or "" when there is no cover.
func coverHash(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// EmbeddedCover re-reads a file's first embedded cover and checks that it still has
// the given hash. The scan records only the hash, so large covers are not held in memory.
func EmbeddedCover(path, hash string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m, err := tag.ReadFrom(f)
	if err != nil {
		return nil, err
	}
	data := coverData(m)
	if data == nil || coverHash(data) != hash {
		return nil, ErrCoverChanged
	}
	return data, nil
}
