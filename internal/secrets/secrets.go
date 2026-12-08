// Package secrets stores passwords in the OS keychain: Windows Credential
// Manager, the Secret Service (GNOME Keyring / KWallet) on Linux, and the
// macOS Keychain. Secrets never touch config.json.
package secrets

import (
	"errors"
	"sync"

	keyring "github.com/zalando/go-keyring"
)

const service = "Ternterm"

// legacyService is the keychain service used before the app was renamed
// from FreeXtern. Keychains can't list a service's keys, so secrets move
// over one at a time, the first time each one is read.
const legacyService = "FreeXtern"

// ErrNotFound is returned by Get when nothing is stored under the key.
var ErrNotFound = errors.New("secret not found")

type Store interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// Keychain is the real OS keychain.
type Keychain struct{}

func (Keychain) Get(key string) (string, error) {
	v, err := keyring.Get(service, key)
	if !errors.Is(err, keyring.ErrNotFound) {
		return v, err
	}
	// Not saved under the new name: try the pre-rename one and copy it
	// over (the old entry stays, so an older build still finds it).
	v, err = keyring.Get(legacyService, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	_ = keyring.Set(service, key, v) // best effort: next read falls back again
	return v, nil
}

func (Keychain) Set(key, value string) error { return keyring.Set(service, key, value) }

// Delete removes the key under both names, so a forgotten password can't
// come back from the pre-rename entry.
func (Keychain) Delete(key string) error {
	err := keyring.Delete(service, key)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	err = keyring.Delete(legacyService, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// Memory is an in-process store for tests.
type Memory struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *Memory) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (s *Memory) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[key] = value
	return nil
}

func (s *Memory) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}
