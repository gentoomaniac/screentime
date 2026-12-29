package client

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func writeConfig(t *testing.T, mode os.FileMode, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "client.toml")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	// WriteFile is subject to the umask.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	captureLogs(t)
	path := writeConfig(t, 0o600, `
server = "https://server:8443"
token = "secret"
fingerprint = "00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF"
poll_interval = "45s"
`)
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Server:       "https://server:8443",
		Token:        "secret",
		Fingerprint:  "00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF",
		PollInterval: 45 * time.Second,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config differs (-want +got):\n%s", diff)
	}
}

func TestLoadConfigDefaultsPollInterval(t *testing.T) {
	captureLogs(t)
	path := writeConfig(t, 0o640, "server = \"https://server\"\ntoken = \"t\"\n")
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.PollInterval != 30*time.Second {
		t.Errorf("poll interval %v, want 30s", got.PollInterval)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct{ content, wantErr string }{
		"not toml":        {"server = ", "config"},
		"no token":        {`server = "https://server"`, "no token"},
		"no server":       {`token = "t"`, "not an https URL"},
		"bad server":      {"server = \"server:8443\"\ntoken = \"t\"", "not an https URL"},
		"plain http":      {"server = \"http://server:8443\"\ntoken = \"t\"", "not an https URL"},
		"unknown key":     {"server = \"https://s\"\ntoken = \"t\"\ntokn = \"x\"", "unknown keys"},
		"bad interval":    {"server = \"https://s\"\ntoken = \"t\"\npoll_interval = \"0s\"", "must be positive"},
		"bad fingerprint": {"server = \"https://s\"\ntoken = \"t\"\nfingerprint = \"12:34\"", "not a SHA-256"},
	} {
		t.Run(name, func(t *testing.T) {
			captureLogs(t)
			_, err := LoadConfig(writeConfig(t, 0o600, tc.content))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadConfigMissing(t *testing.T) {
	captureLogs(t)
	_, err := LoadConfig(filepath.Join(t.TempDir(), "none.toml"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error %v, want one wrapping ErrNotExist", err)
	}
}

func TestLoadConfigWarnsWhenReadableByOthers(t *testing.T) {
	captureLogs(t, "config file is readable by others, it holds the token: use mode 0600 or 0640")
	path := writeConfig(t, 0o644, "server = \"https://server\"\ntoken = \"t\"\n")
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
}

// pinnedGet fetches from a TLS test server through the client of a config with the given
// fingerprint (the server's own if it is empty) and returns the error.
func pinnedGet(t *testing.T, fingerprint func(der []byte) string) (bool, error) {
	t.Helper()
	var served atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served.Store(true) }))
	t.Cleanup(server.Close)

	config := Config{Fingerprint: fingerprint(server.Certificate().Raw)}
	client, err := config.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Get(server.URL)
	if err == nil {
		response.Body.Close()
	}
	return served.Load(), err
}

func fingerprintOf(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func TestHTTPClientAcceptsPinnedCertificate(t *testing.T) {
	// The test server's certificate is not signed by a CA the client trusts.
	if _, err := pinnedGet(t, fingerprintOf); err != nil {
		t.Errorf("pinned certificate refused: %v", err)
	}
}

func TestHTTPClientRefusesOtherFingerprint(t *testing.T) {
	served, err := pinnedGet(t, func(der []byte) string { return fingerprintOf(append([]byte("x"), der...)) })
	if err == nil || !strings.Contains(err.Error(), "does not match the configured fingerprint") {
		t.Errorf("error %v, want a fingerprint mismatch", err)
	}
	if served {
		t.Error("request reached the server")
	}
}

func TestHTTPClientWithoutFingerprintUsesSystemCAs(t *testing.T) {
	served, err := pinnedGet(t, func([]byte) string { return "" })
	if err == nil {
		t.Error("self-signed certificate accepted without a fingerprint")
	}
	if served {
		t.Error("request reached the server")
	}
}

func TestHTTPClientFollowsNoRedirect(t *testing.T) {
	var elsewhere atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Store(true) }))
	t.Cleanup(target.Close)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	client, err := Config{Fingerprint: fingerprintOf(server.Certificate().Raw)}.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}

	request, err := http.NewRequest(http.MethodPost, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret")
	response, err := client.Do(request)
	if err == nil {
		response.Body.Close()
		t.Error("redirect was followed")
	}
	if elsewhere.Load() {
		t.Error("request reached the redirect target")
	}
}
