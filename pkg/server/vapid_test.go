package server

import (
	"crypto/ecdh"
	"encoding/base64"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestVAPIDKeysAreMadeOnceAndKept(t *testing.T) {
	dir := t.TempDir()
	first, err := LoadVAPIDKeys(dir)
	if err != nil {
		t.Fatal(err)
	}

	public, err := base64.RawURLEncoding.DecodeString(first.Public)
	if err != nil {
		t.Fatal(err)
	}
	private, err := base64.RawURLEncoding.DecodeString(first.Private)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.P256().NewPrivateKey(private)
	if err != nil {
		t.Fatalf("private key: %v", err)
	}
	if string(key.PublicKey().Bytes()) != string(public) {
		t.Error("the public key does not belong to the private key")
	}

	info, err := os.Stat(filepath.Join(dir, "vapid.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("vapid.json mode = %v, want 0600", info.Mode().Perm())
	}

	second, err := LoadVAPIDKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Errorf("second start = %+v, want the first keys %+v", second, first)
	}
}

func TestVAPIDKeysRefuseAFileWithoutKeys(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vapid.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadVAPIDKeys(dir); err == nil {
		t.Error("an empty vapid.json was accepted; replacing it would unsubscribe every device")
	}
}

func TestVAPIDKeysConcurrentFirstStartsShareOnePair(t *testing.T) {
	// Without the lock the two would each make a pair and one would replace the other. That
	// happens in most rounds, not in every one, so there are several.
	for round := range 20 {
		dir := t.TempDir()
		var wg sync.WaitGroup
		results := make([]VAPIDKeys, 2)
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				keys, err := LoadVAPIDKeys(dir)
				if err != nil {
					t.Error(err)
				}
				results[i] = keys
			}()
		}
		wg.Wait()
		onDisk, err := LoadVAPIDKeys(dir)
		if err != nil {
			t.Fatal(err)
		}
		if results[0] != onDisk || results[1] != onDisk {
			t.Fatalf("round %d: the starts got %+v and %+v, the file has %+v", round, results[0], results[1], onDisk)
		}
	}
}
