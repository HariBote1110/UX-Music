package relayservice

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"io"
)

// Response caches must reproduce lease URLs for idempotency. Encrypt these
// exceptional reversible copies with a process-only key; lease lookup uses hashes.
func (s *Service) initialiseSealing() {
	var key [32]byte
	if _, e := io.ReadFull(s.options.Random, key[:]); e != nil {
		s.initialError = e
		return
	}
	block, e := aes.NewCipher(key[:])
	if e != nil {
		s.initialError = e
		return
	}
	s.sealed, s.initialError = cipher.NewGCM(block)
}

// seal is serialised by the registry mutex. Nonces never repeat for this key.
// A failed initialiseSealing leaves s.sealed nil; seal and unseal then degrade
// to nil (which callers reject) instead of panicking on the nil AEAD.
func (s *Service) seal(b []byte) []byte {
	if s.sealed == nil {
		return nil
	}
	s.sealSequence++
	nonce := make([]byte, s.sealed.NonceSize())
	binary.BigEndian.PutUint64(nonce[len(nonce)-8:], s.sealSequence)
	return s.sealed.Seal(nonce, nonce, b, nil)
}
func (s *Service) unseal(b []byte) []byte {
	if s.sealed == nil {
		return nil
	}
	n := s.sealed.NonceSize()
	if len(b) < n {
		return nil
	}
	plain, e := s.sealed.Open(nil, b[:n], b[n:], nil)
	if e != nil {
		return nil
	}
	return plain
}
