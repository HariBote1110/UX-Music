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
	"io"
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
func (s *Service) prepareTLS(snap repository.Snapshot, q *repository.CommitRequest) (tls.Certificate, string, error) {
	record, exists, e := read[api.TlsIdentityRecord](snap, storage.TlsIdentity, storage.SingletonID)
	if e != nil {
		return tls.Certificate{}, "", e
	}
	if s.options.Secrets == nil {
		return tls.Certificate{}, "", apicore.InternalError()
	}
	generation := "1"
	if exists {
		key, e := s.options.Secrets.Get(record.PrivateKeyRef)
		if e != nil {
			return tls.Certificate{}, "", failure(e)
		}
		cert, e := tls.X509KeyPair([]byte(record.CertificatePem), key)
		if e != nil {
			return tls.Certificate{}, "", failure(e)
		}
		leaf, e := x509.ParseCertificate(cert.Certificate[0])
		if e != nil {
			return tls.Certificate{}, "", failure(e)
		}
		private, ok := cert.PrivateKey.(*ecdsa.PrivateKey)
		if !ok || private.Curve != elliptic.P256() || pinOf(leaf) != record.SpkiFingerprint || !leaf.NotBefore.Equal(record.NotBefore) || !leaf.NotAfter.Equal(record.NotAfter) {
			return tls.Certificate{}, "", apicore.InternalError()
		}
		cert.Leaf = leaf
		if s.options.Clock().Before(record.NotAfter) {
			return cert, record.SpkiFingerprint, nil
		}
		generation, e = next(record.Generation)
		if e != nil {
			return tls.Certificate{}, "", e
		}
	}
	reader := randomReader{s}
	private, e := ecdsa.GenerateKey(elliptic.P256(), reader)
	if e != nil {
		return tls.Certificate{}, "", failure(e)
	}
	serial := make([]byte, 16)
	if _, e = io.ReadFull(reader, serial); e != nil {
		return tls.Certificate{}, "", failure(e)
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
		return tls.Certificate{}, "", failure(e)
	}
	privateDER, e := x509.MarshalPKCS8PrivateKey(private)
	if e != nil {
		return tls.Certificate{}, "", failure(e)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	leaf, e := x509.ParseCertificate(der)
	if e != nil {
		return tls.Certificate{}, "", failure(e)
	}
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
