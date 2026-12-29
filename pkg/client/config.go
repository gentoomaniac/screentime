package client

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/rs/zerolog/log"
)

const (
	defaultPollInterval = 30 * time.Second
	pollTimeout         = 10 * time.Second
)

// Config is the client's config file, see design/client.md.
type Config struct {
	// Server is the base URL of the server, e.g. https://server:8443. It must be https: the
	// token is never sent in plain text.
	Server string `toml:"server"`
	// Token is the computer's token, as the server printed it when the computer was added.
	Token string `toml:"token"`
	// Fingerprint pins the server's certificate: SHA-256 of its DER encoding in hex, with or
	// without colons. Empty means the certificate must be valid for the system's CAs.
	Fingerprint  string        `toml:"fingerprint"`
	PollInterval time.Duration `toml:"poll_interval"`
}

// LoadConfig reads the config file. A missing file gives an error wrapping fs.ErrNotExist. A
// file that others can read is only warned about: it holds the token, but refusing to start
// would leave the computer without limits.
func LoadConfig(path string) (Config, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if info.Mode().Perm()&0o007 != 0 {
		log.Warn().Str("path", path).Stringer("mode", info.Mode().Perm()).
			Msg("config file is readable by others, it holds the token: use mode 0600 or 0640")
	}

	config := Config{PollInterval: defaultPollInterval}
	meta, err := toml.DecodeFile(path, &config)
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		return Config{}, fmt.Errorf("config %s: unknown keys %v", path, undecoded)
	}
	if config.Token == "" {
		return Config{}, fmt.Errorf("config %s: no token", path)
	}
	if u, err := url.Parse(config.Server); err != nil || u.Host == "" || u.Scheme != "https" {
		return Config{}, fmt.Errorf("config %s: server %q is not an https URL", path, config.Server)
	}
	if config.PollInterval <= 0 {
		return Config{}, fmt.Errorf("config %s: poll_interval must be positive", path)
	}
	if _, err := parseFingerprint(config.Fingerprint); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return config, nil
}

// parseFingerprint returns the pinned SHA-256, or nil for an empty fingerprint.
func parseFingerprint(fingerprint string) ([]byte, error) {
	if fingerprint == "" {
		return nil, nil
	}
	sum, err := hex.DecodeString(strings.ReplaceAll(fingerprint, ":", ""))
	if err != nil || len(sum) != sha256.Size {
		return nil, fmt.Errorf("fingerprint %q is not a SHA-256 in hex", fingerprint)
	}
	return sum, nil
}

// HTTPClient returns the client to reach the server with. With a fingerprint the server's
// certificate must match it, whatever its name or issuer; without, the system's CAs decide. A
// wrong fingerprint is an error, never a fallback to the CAs.
func (c Config) HTTPClient() (*http.Client, error) {
	pinned, err := parseFingerprint(c.Fingerprint)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if pinned != nil {
		transport.TLSClientConfig = &tls.Config{
			// Only the default chain and name check is skipped; the pin below replaces it.
			InsecureSkipVerify: true, //nolint:gosec
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("server sent no certificate")
				}
				sum := sha256.Sum256(rawCerts[0])
				if subtle.ConstantTimeCompare(sum[:], pinned) != 1 {
					return errors.New("server certificate does not match the configured fingerprint")
				}
				return nil
			},
		}
	}
	return &http.Client{
		Transport: transport,
		Timeout:   pollTimeout,
		// The server never redirects, so a redirect means something is wrong, and following it
		// would send the token on to somewhere the pin does not cover.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("server redirected, not following it")
		},
	}, nil
}
