package apihttp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

type Identity struct {
	Certificate tls.Certificate
	dir         string
}

func (i *Identity) SPKIPin() string {
	leaf, e := x509.ParseCertificate(i.Certificate.Certificate[0])
	if e != nil {
		return ""
	}
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// LoadOrCreateIdentity never replaces a persisted key implicitly. A missing
// certificate is reissued with that key, including after interrupted rotation.
func LoadOrCreateIdentity(dir string) (*Identity, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	keyBytes, ke := os.ReadFile(kp)
	_, ce := os.Stat(cp)
	var key *ecdsa.PrivateKey
	if errors.Is(ke, os.ErrNotExist) {
		if !errors.Is(ce, os.ErrNotExist) {
			return nil, errors.New("certificate exists without private key")
		}
		var e error
		key, e = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return nil, e
		}
		der, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			return nil, e
		}
		f, e := os.OpenFile(kp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		e = pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
		closeErr := f.Close()
		if e != nil {
			return nil, e
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else {
		if ke != nil {
			return nil, ke
		}
		block, _ := pem.Decode(keyBytes)
		if block == nil {
			return nil, errors.New("invalid private key PEM")
		}
		v, e := x509.ParsePKCS8PrivateKey(block.Bytes)
		if e != nil {
			return nil, e
		}
		var ok bool
		key, ok = v.(*ecdsa.PrivateKey)
		if !ok || key.Curve != elliptic.P256() {
			return nil, errors.New("ECDSA P-256 key required")
		}
	}
	if e := os.Chmod(kp, 0600); e != nil {
		return nil, e
	}
	if errors.Is(ce, os.ErrNotExist) {
		if e := issueCertificate(cp, key); e != nil {
			return nil, e
		}
	} else if ce != nil {
		return nil, ce
	}
	cert, e := tls.LoadX509KeyPair(cp, kp)
	if e != nil {
		return nil, e
	}
	cert.Leaf, e = x509.ParseCertificate(cert.Certificate[0])
	if e != nil {
		return nil, e
	}
	if time.Now().After(cert.Leaf.NotAfter) {
		if e := issueCertificate(cp, key); e != nil {
			return nil, e
		}
		return LoadOrCreateIdentity(dir)
	}
	return &Identity{Certificate: cert, dir: dir}, nil
}
func issueCertificate(path string, key *ecdsa.PrivateKey) error {
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if e != nil {
		return e
	}
	now := time.Now().Add(-time.Minute)
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "UX Music"}, NotBefore: now, NotAfter: now.Add(825 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".cert-*.pem")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// RotateCertificate returns a new identity on next load; existing TLS configs
// continue using their original certificate until the caller replaces them.
func (i *Identity) RotateCertificate() error {
	key, ok := i.Certificate.PrivateKey.(*ecdsa.PrivateKey)
	if !ok || i.dir == "" {
		return fmt.Errorf("persisted ECDSA identity required")
	}
	return issueCertificate(filepath.Join(i.dir, "cert.pem"), key)
}
func TLSConfig(i *Identity) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{i.Certificate}, NextProtos: []string{"h2", "http/1.1"}}
}
