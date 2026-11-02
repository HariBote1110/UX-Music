package tlsspike

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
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
	Certificate    tls.Certificate
	Fingerprint    string
	HexFingerprint string
	DeviceID       string
}

// LoadOrCreate preserves the device key and pin across restarts. Missing halves
// or invalid persisted credentials are errors rather than implicit key rotation.
func LoadOrCreate(dir string, hosts []string) (*Identity, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	_, ce := os.Stat(cp)
	_, ke := os.Stat(kp)
	if errors.Is(ce, os.ErrNotExist) && errors.Is(ke, os.ErrNotExist) {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return nil, e
		}
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return nil, e
		}
		now := time.Now().Add(-time.Minute)
		tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "UX Music TLS spike"}, NotBefore: now, NotAfter: now.Add(825 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
		for _, host := range append([]string{"localhost"}, hosts...) {
			if ip := net.ParseIP(host); ip != nil {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
			} else {
				tmpl.DNSNames = append(tmpl.DNSNames, host)
			}
		}
		der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if e != nil {
			return nil, e
		}
		keyDER, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			return nil, e
		}
		if e = writePEM(kp, "PRIVATE KEY", keyDER); e != nil {
			return nil, e
		}
		if e = writePEM(cp, "CERTIFICATE", der); e != nil {
			return nil, e
		}
	} else if ce != nil || ke != nil {
		return nil, fmt.Errorf("incomplete certificate state: certificate=%v key=%v", ce, ke)
	}
	if e := os.Chmod(kp, 0600); e != nil {
		return nil, e
	}
	cert, e := tls.LoadX509KeyPair(cp, kp)
	if e != nil {
		return nil, e
	}
	cert.Leaf, e = x509.ParseCertificate(cert.Certificate[0])
	if e != nil {
		return nil, e
	}
	sum := sha256.Sum256(cert.Leaf.RawSubjectPublicKeyInfo)
	return &Identity{Certificate: cert, Fingerprint: base64.RawURLEncoding.EncodeToString(sum[:]), HexFingerprint: hex.EncodeToString(sum[:]), DeviceID: "dev_" + hex.EncodeToString(sum[:16])}, nil
}
func writePEM(path, kind string, der []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	e = pem.Encode(f, &pem.Block{Type: kind, Bytes: der})
	closeErr := f.Close()
	if e != nil {
		return e
	}
	return closeErr
}
func TLSConfig(id *Identity) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{id.Certificate}, NextProtos: []string{"h2", "http/1.1"}}
}
