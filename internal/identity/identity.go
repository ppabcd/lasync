// Package identity is this device's TLS key and self-signed certificate.
package identity

// Device security, in short:
//
//   - Every device has an ECDSA key and a self-signed certificate (identity-*.pem in the
//     config dir). All device-to-device traffic is TLS 1.3 with certificates on both sides.
//   - A new device must be CONNECTED first: both screens show a 6-digit code derived from
//     both certificates and a nonce from each side (see sas.go). A machine in the middle has
//     to use its own certificates, and the commitment keeps it from choosing them to make
//     the codes match, so the two screens show different codes (1 in a million it does not).
//   - Both sides must accept. The trust is either "always" (saved) or "this session"
//     (dropped once the device is gone for sessionGrace, or when LaSync restarts).
//   - From then on the fingerprint is pinned: send, sync and speed test only talk to it.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"lansync/internal/fsutil"
)

// Identity is this device's certificate and its fingerprint.
type Identity struct {
	Cert tls.Certificate
	FP   string // SHA-256 of the certificate, hex
}

type identityFiles struct {
	cert, key string
}

// Fingerprint is the SHA-256 of a DER certificate, hex.
func Fingerprint(der []byte) string {
	h := sha256.Sum256(der)
	return hex.EncodeToString(h[:])
}

// Load reads this device's certificate, creating one on first start.
func Load(dir, deviceID string) (*Identity, error) {
	files := identityFiles{cert: filepath.Join(dir, "identity-cert.pem"), key: filepath.Join(dir, "identity-key.pem")}
	if c, err := tls.LoadX509KeyPair(files.cert, files.key); err == nil {
		return &Identity{Cert: c, FP: Fingerprint(c.Certificate[0])}, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := createIdentity(files, deviceID); err != nil {
		return nil, err
	}
	c, err := tls.LoadX509KeyPair(files.cert, files.key)
	if err != nil {
		return nil, err
	}
	id := &Identity{Cert: c, FP: Fingerprint(c.Certificate[0])}
	log.Printf("🔐 created a new device identity (fingerprint %s…)", id.FP[:16])
	return id, nil
}

func createIdentity(files identityFiles, deviceID string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := certTemplate(deviceID)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(files.key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	return fsutil.WriteAtomic(files.cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func certTemplate(deviceID string) *x509.Certificate {
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "LaSync " + deviceID},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Now().AddDate(30, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
}
