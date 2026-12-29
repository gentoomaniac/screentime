package server

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var tlsNow = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func TestServerCertificateMakesSelfSignedOnce(t *testing.T) {
	dir := t.TempDir()
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	first, err := ServerCertificate("", "", dir, []string{"screentime.home", "192.168.1.5"}, tlsNow)
	if err != nil {
		t.Fatal(err)
	}

	for file, wantMode := range map[string]os.FileMode{"tls-key.pem": 0o600, "tls-cert.pem": 0o644} {
		info, err := os.Stat(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != wantMode {
			t.Errorf("%s mode = %v, want %v", file, info.Mode().Perm(), wantMode)
		}
	}

	parsed, err := x509.ParseCertificate(first.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{hostname, "screentime.home"}
	if !slices.Equal(parsed.DNSNames, wantNames) {
		t.Errorf("DNS names = %v, want %v", parsed.DNSNames, wantNames)
	}
	if len(parsed.IPAddresses) != 1 || parsed.IPAddresses[0].String() != "192.168.1.5" {
		t.Errorf("IP addresses = %v, want [192.168.1.5]", parsed.IPAddresses)
	}
	if got, want := parsed.NotAfter.Sub(tlsNow), 10*365*24*time.Hour; got != want {
		t.Errorf("valid for %v after now, want %v", got, want)
	}

	second, err := ServerCertificate("", "", dir, nil, tlsNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if Fingerprint(second) != Fingerprint(first) {
		t.Errorf("second start made a new certificate: %s, first %s", Fingerprint(second), Fingerprint(first))
	}
}

func TestFingerprintIsSHA256OfTheCertificateInTheFile(t *testing.T) {
	dir := t.TempDir()
	cert, err := ServerCertificate("", "", dir, nil, tlsNow)
	if err != nil {
		t.Fatal(err)
	}

	pemBytes, err := os.ReadFile(filepath.Join(dir, "tls-cert.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(pemBytes)
	sum := sha256.Sum256(block.Bytes)
	hexSum := strings.ToUpper(hex.EncodeToString(sum[:]))
	var want []string
	for i := 0; i < len(hexSum); i += 2 {
		want = append(want, hexSum[i:i+2])
	}

	if got := Fingerprint(cert); got != strings.Join(want, ":") {
		t.Errorf("fingerprint = %s, want %s", got, strings.Join(want, ":"))
	}
}

func TestServerCertificateUsesConfiguredPair(t *testing.T) {
	other := t.TempDir()
	configured, err := ServerCertificate("", "", other, nil, tlsNow)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()

	got, err := ServerCertificate(filepath.Join(other, "tls-cert.pem"), filepath.Join(other, "tls-key.pem"), dataDir, nil, tlsNow)
	if err != nil {
		t.Fatal(err)
	}

	if Fingerprint(got) != Fingerprint(configured) {
		t.Errorf("fingerprint = %s, want the configured certificate's %s", Fingerprint(got), Fingerprint(configured))
	}
	if entries, _ := os.ReadDir(dataDir); len(entries) != 0 {
		t.Errorf("data dir has %d files, want none: a configured certificate must not make a self-signed one", len(entries))
	}
}

func TestServerCertificateConcurrentFirstStartsShareOnePair(t *testing.T) {
	dir := t.TempDir()
	const starts = 8
	fingerprints := make([]string, starts)
	errs := make([]error, starts)
	var wg sync.WaitGroup
	for i := range starts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cert, err := ServerCertificate("", "", dir, nil, tlsNow)
			errs[i] = err
			if err == nil {
				fingerprints[i] = Fingerprint(cert)
			}
		}()
	}
	wg.Wait()

	for i := range starts {
		if errs[i] != nil {
			t.Fatalf("start %d: %v", i, errs[i])
		}
		if fingerprints[i] != fingerprints[0] {
			t.Errorf("start %d got certificate %s, start 0 got %s", i, fingerprints[i], fingerprints[0])
		}
	}
	// LoadX509KeyPair fails if the files on disk are a certificate and a key that don't match.
	onDisk, err := ServerCertificate("", "", dir, nil, tlsNow)
	if err != nil {
		t.Fatal(err)
	}
	if Fingerprint(onDisk) != fingerprints[0] {
		t.Errorf("certificate on disk is %s, starts got %s", Fingerprint(onDisk), fingerprints[0])
	}
}

func TestServerCertificateNeedsBothCertAndKey(t *testing.T) {
	if _, err := ServerCertificate("cert.pem", "", t.TempDir(), nil, tlsNow); err == nil {
		t.Error("accepted a certificate without a key")
	}
}
