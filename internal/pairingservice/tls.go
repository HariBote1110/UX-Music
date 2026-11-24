package pairingservice

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func dnsName(id string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(id) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteRune(c)
		} else {
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "host"
	}
	if len(name) > 63 {
		name = strings.TrimRight(name[:46], "-") + "-" + hashBytes([]byte(id))[:16]
	}
	return name
}
func pinOf(cert *x509.Certificate) string {
	h := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// tlsRenewalWindow is how long before NotAfter a stored certificate is
// re-issued. The key is kept, so the SPKI pin (and every paired device's pin)
// stays the same.
const tlsRenewalWindow = 30 * 24 * time.Hour

// errTLSKeyUnusable marks a stored key that is present but cannot be used
// (not PEM, not PKCS#8, or not P-256 ECDSA), as opposed to a failure of the
// secret store itself.
var errTLSKeyUnusable = errors.New("tls key is unusable")

// loadTLSKey reads the stored PKCS#8 P-256 private key. Store errors are
// returned unchanged so callers can tell an absent key (fs.ErrNotExist)
// from a transient failure; unusable content wraps errTLSKeyUnusable.
func (s *Service) loadTLSKey(ref string) (*ecdsa.PrivateKey, error) {
	b, e := s.options.Secrets.Get(ref)
	if e != nil {
		return nil, e
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, fmt.Errorf("%w: not PEM", errTLSKeyUnusable)
	}
	k, e := x509.ParsePKCS8PrivateKey(block.Bytes)
	if e != nil {
		return nil, fmt.Errorf("%w: %v", errTLSKeyUnusable, e)
	}
	private, ok := k.(*ecdsa.PrivateKey)
	if !ok || private.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: not P-256 ECDSA", errTLSKeyUnusable)
	}
	return private, nil
}

// issueTLSCertificate signs a 10-year self-signed certificate for key.
func (s *Service) issueTLSCertificate(reader io.Reader, private *ecdsa.PrivateKey) ([]byte, *x509.Certificate, error) {
	serial := make([]byte, 16)
	if _, e := io.ReadFull(reader, serial); e != nil {
		return nil, nil, failure(e)
	}
	serial[0] &= 0x7f
	serial[15] |= 1
	now := s.options.Clock().UTC().Truncate(time.Second)
	template := x509.Certificate{
		SerialNumber:          new(big.Int).SetBytes(serial),
		Subject:               pkix.Name{CommonName: "UX Music"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		DNSNames:              []string{"ux-music.local", dnsName(s.options.HostDeviceID())},
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, e := x509.CreateCertificate(reader, &template, &template, &private.PublicKey, private)
	if e != nil {
		return nil, nil, failure(e)
	}
	leaf, e := x509.ParseCertificate(der)
	if e != nil {
		return nil, nil, failure(e)
	}
	return der, leaf, nil
}

func (s *Service) prepareTLS(snap repository.Snapshot, q *repository.CommitRequest) (tls.Certificate, string, error) {
	record, exists, e := read[api.TlsIdentityRecord](snap, storage.TlsIdentity, storage.SingletonID)
	if e != nil {
		return tls.Certificate{}, "", e
	}
	if s.options.Secrets == nil {
		return tls.Certificate{}, "", apicore.InternalError()
	}
	generation := "1"
	reader := randomReader{s}
	if exists {
		now := s.options.Clock()
		private, keyErr := s.loadTLSKey(record.PrivateKeyRef)
		if keyErr != nil && !errors.Is(keyErr, fs.ErrNotExist) && !errors.Is(keyErr, errTLSKeyUnusable) && !errors.Is(keyErr, errInvalidSecretFile) {
			// A store failure that is neither an absent key nor an unusable
			// entry must not be mistaken for a missing key: replacing the key
			// would invalidate every existing pairing. Leave the stored
			// identity untouched and surface the failure instead.
			return tls.Certificate{}, "", failure(keyErr)
		}
		if keyErr == nil {
			// Same key: reuse the stored certificate while it is comfortably
			// valid, otherwise re-certify the key so the pin does not change.
			// A stored certificate that does not parse is also re-issued.
			leaf, certErr := x509.ParseCertificate(pemBlockBytes(record.CertificatePem))
			if certErr != nil || matchesKey(leaf, private) {
				if certErr == nil && now.Before(record.NotAfter.Add(-tlsRenewalWindow)) && pinOf(leaf) == record.SpkiFingerprint && leaf.NotBefore.Equal(record.NotBefore) && leaf.NotAfter.Equal(record.NotAfter) {
					return tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: private, Leaf: leaf}, record.SpkiFingerprint, nil
				}
				der, renewed, e := s.issueTLSCertificate(reader, private)
				if e != nil {
					return tls.Certificate{}, "", e
				}
				pin := pinOf(renewed)
				record.CertificatePem = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
				record.SpkiFingerprint = pin
				record.NotBefore = renewed.NotBefore
				record.NotAfter = renewed.NotAfter
				put(q, storage.TlsIdentity, storage.SingletonID, record)
				return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private, Leaf: renewed}, pin, nil
			}
		}
		// The key is missing, unreadable or does not match the certificate:
		// a new key is unavoidable, so paired devices must pair again.
		generation, e = next(record.Generation)
		if e != nil {
			return tls.Certificate{}, "", e
		}
		fmt.Println("[LAN] TLS key replaced; paired devices must pair again")
	}
	private, e := ecdsa.GenerateKey(elliptic.P256(), reader)
	if e != nil {
		return tls.Certificate{}, "", failure(e)
	}
	der, leaf, e := s.issueTLSCertificate(reader, private)
	if e != nil {
		return tls.Certificate{}, "", e
	}
	privateDER, e := x509.MarshalPKCS8PrivateKey(private)
	if e != nil {
		return tls.Certificate{}, "", failure(e)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	pin := pinOf(leaf)
	refBytes, e := s.random(16)
	if e != nil {
		return tls.Certificate{}, "", e
	}
	ref := "tls_" + hashBytes(refBytes)[:32]
	if e = s.options.Secrets.Put(ref, keyPEM); e != nil {
		return tls.Certificate{}, "", failure(e)
	}
	record = api.TlsIdentityRecord{CertificatePem: string(certificatePEM), SpkiFingerprint: pin, NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter, Generation: generation, PrivateKeyRef: ref}
	put(q, storage.TlsIdentity, storage.SingletonID, record)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private, Leaf: leaf}, pin, nil
}

// pemBlockBytes returns the DER bytes of the first PEM block, or nil.
func pemBlockBytes(certificatePEM string) []byte {
	block, _ := pem.Decode([]byte(certificatePEM))
	if block == nil {
		return nil
	}
	return block.Bytes
}

// matchesKey reports whether leaf was issued for private's public key. A nil
// leaf (unparseable certificate) matches nothing.
func matchesKey(leaf *x509.Certificate, private *ecdsa.PrivateKey) bool {
	if leaf == nil {
		return false
	}
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	return ok && pub.Equal(&private.PublicKey)
}
func (s *Service) TLSIdentity(ctx context.Context) (tls.Certificate, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempt := 0; attempt < 8; attempt++ {
		if e := ctx.Err(); e != nil {
			return tls.Certificate{}, "", failure(e)
		}
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return tls.Certificate{}, "", failure(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		cert, pin, e := s.prepareTLS(snap, &q)
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return tls.Certificate{}, "", e
		}
		if len(q.Entities) == 0 {
			return cert, pin, nil
		}
		q.Receipts = []repository.Receipt{{Key: "pairingservice:tls:" + digest(pin), Response: raw(pin)}}
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return tls.Certificate{}, "", failure(e)
		}
		return cert, pin, nil
	}
	return tls.Certificate{}, "", apicore.ResourceBusy()
}
func (s *Service) TLSConfig(ctx context.Context) (*tls.Config, error) {
	cert, _, e := s.TLSIdentity(ctx)
	if e != nil {
		return nil, e
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}, Certificates: []tls.Certificate{cert}}, nil
}
