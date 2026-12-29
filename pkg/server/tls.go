// Package server serves the Connect API to the clients (design/server.md).
package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	selfSignedCertFile = "tls-cert.pem"
	selfSignedKeyFile  = "tls-key.pem"
	selfSignedLifetime = 10 * 365 * 24 * time.Hour
)

// ServerCertificate returns the certificate to serve with. With certFile and keyFile set it loads
// those. Otherwise it uses the self-signed certificate in dataDir, making it first if it does not
// exist (design/security.md). hostnames are the names it is valid for, besides the machine's own.
func ServerCertificate(certFile, keyFile, dataDir string, hostnames []string, now time.Time) (tls.Certificate, error) {
	if certFile != "" || keyFile != "" {
		if certFile == "" || keyFile == "" {
			return tls.Certificate{}, errors.New("set both the TLS certificate and key, or neither")
		}
		return tls.LoadX509KeyPair(certFile, keyFile)
	}

	selfCert := filepath.Join(dataDir, selfSignedCertFile)
	selfKey := filepath.Join(dataDir, selfSignedKeyFile)
	// The certificate is renamed into place last, so if it exists the pair is complete.
	if _, err := os.Stat(selfCert); errors.Is(err, os.ErrNotExist) {
		if err := makeSelfSigned(dataDir, hostnames, now); err != nil {
			return tls.Certificate{}, fmt.Errorf("make self-signed certificate: %w", err)
		}
	} else if err != nil {
		return tls.Certificate{}, err
	}
	return tls.LoadX509KeyPair(selfCert, selfKey)
}

// makeSelfSigned writes the self-signed pair unless another process made it first: serve and
// add-computer can start together, and two pairs written over each other would not match.
func makeSelfSigned(dataDir string, extraNames []string, now time.Time) error {
	lock, err := os.OpenFile(filepath.Join(dataDir, "tls.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // closing releases the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	certFile := filepath.Join(dataDir, selfSignedCertFile)
	if _, err := os.Stat(certFile); err == nil {
		return nil
	}

	hostname, err := os.Hostname()
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return err
	}
	template := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "screentime-server"},
		NotBefore:    now.Add(-time.Hour), // tolerate a client clock slightly behind
		NotAfter:     now.Add(selfSignedLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, name := range append([]string{hostname}, extraNames...) {
		if ip := net.ParseIP(name); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, name)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	// The key first: the certificate's existence is what ServerCertificate checks.
	keyFile := filepath.Join(dataDir, selfSignedKeyFile)
	if err := writeFileAtomically(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	return writeFileAtomically(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

// writeFileAtomically writes to a temporary file in the same directory and renames it, so a
// reader never sees half a file.
func writeFileAtomically(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Fingerprint is the SHA-256 of the certificate's DER encoding, in hex with colons: what a
// client pins (design/security.md).
func Fingerprint(cert tls.Certificate) string {
	sum := sha256.Sum256(cert.Certificate[0])
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}
