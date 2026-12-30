package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/SherClockHolmes/webpush-go"
)

const vapidFile = "vapid.json"

// VAPIDKeys are the server's P-256 key pair that the push services know it by (design/push.md),
// both base64url without padding.
type VAPIDKeys struct {
	Private string `json:"private"`
	Public  string `json:"public"`
}

// LoadVAPIDKeys returns the keys in dataDir, making them first if there are none yet.
func LoadVAPIDKeys(dataDir string) (VAPIDKeys, error) {
	path := filepath.Join(dataDir, vapidFile)
	// The file is renamed into place whole, so if it exists it is complete.
	keys, err := readVAPIDKeys(path)
	if errors.Is(err, os.ErrNotExist) {
		return makeVAPIDKeys(dataDir)
	}
	return keys, err
}

func readVAPIDKeys(path string) (VAPIDKeys, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return VAPIDKeys{}, err
	}
	var keys VAPIDKeys
	if err := json.Unmarshal(content, &keys); err != nil {
		return VAPIDKeys{}, fmt.Errorf("%s: %w", path, err)
	}
	if keys.Private == "" || keys.Public == "" {
		return VAPIDKeys{}, fmt.Errorf("%s: no keys in it", path)
	}
	return keys, nil
}

// makeVAPIDKeys writes a new pair unless another process made one first, as for the certificate.
func makeVAPIDKeys(dataDir string) (VAPIDKeys, error) {
	lock, err := os.OpenFile(filepath.Join(dataDir, "vapid.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return VAPIDKeys{}, err
	}
	defer lock.Close() // closing releases the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return VAPIDKeys{}, err
	}
	path := filepath.Join(dataDir, vapidFile)
	if keys, err := readVAPIDKeys(path); !errors.Is(err, os.ErrNotExist) {
		return keys, err
	}

	var keys VAPIDKeys
	if keys.Private, keys.Public, err = webpush.GenerateVAPIDKeys(); err != nil {
		return VAPIDKeys{}, fmt.Errorf("make VAPID keys: %w", err)
	}
	content, err := json.Marshal(keys)
	if err != nil {
		return VAPIDKeys{}, err
	}
	return keys, writeFileAtomically(path, content, 0o600)
}
