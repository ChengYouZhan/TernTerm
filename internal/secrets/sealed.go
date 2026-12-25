package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Sealer encrypts with a key that never leaves the platform's key store
// (the Android Keystore).
type Sealer interface {
	Seal(plain []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

// Sealed is a file of secrets, each encrypted by a Sealer.
type Sealed struct {
	path   string
	sealer Sealer
	mu     sync.Mutex
}

func NewSealed(path string, s Sealer) *Sealed { return &Sealed{path: path, sealer: s} }

func (s *Sealed) load() (map[string][]byte, error) {
	m := map[string][]byte{}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("secrets file is corrupt: %w", err)
	}
	return m, nil
}

func (s *Sealed) save(m map[string][]byte) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Sealed) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return "", err
	}
	sealed, ok := m[key]
	if !ok {
		return "", ErrNotFound
	}
	plain, err := s.sealer.Open(sealed)
	if err != nil {
		return "", fmt.Errorf("saved secret can't be decrypted, enter it again: %w", err)
	}
	return string(plain), nil
}

func (s *Sealed) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return err
	}
	if m[key], err = s.sealer.Seal([]byte(value)); err != nil {
		return err
	}
	return s.save(m)
}

func (s *Sealed) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := m[key]; !ok {
		return nil
	}
	delete(m, key)
	return s.save(m)
}
