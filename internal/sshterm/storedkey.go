package sshterm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"

	"ternterm/internal/secrets"
)

// StoredKeyPrefix marks a KeyPath that names a private key kept in the
// secrets store instead of a file. Android uses it: a picked file can't be
// read again later by its path.
const StoredKeyPrefix = "secret:"

// ImportKey stores a private key and returns the KeyPath to use for it.
// A passphrase-protected key stays protected.
func (m *Module) ImportKey(pem []byte) (string, error) {
	_, err := ssh.ParsePrivateKey(pem)
	var pm *ssh.PassphraseMissingError
	if err != nil && !errors.As(err, &pm) {
		return "", fmt.Errorf("not a supported private key: %w", err)
	}
	sum := sha256.Sum256(pem)
	name := "sshkey:" + hex.EncodeToString(sum[:8])
	if err := m.secrets.Set(name, string(pem)); err != nil {
		return "", err
	}
	return StoredKeyPrefix + name, nil
}

// ForgetUnusedKey deletes a stored key once no profile uses it.
func (m *Module) ForgetUnusedKey(keyPath string) error {
	name, ok := strings.CutPrefix(keyPath, StoredKeyPrefix)
	if !ok {
		return nil
	}
	for _, p := range m.store.SSHProfiles() {
		if p.KeyPath == keyPath {
			return nil
		}
	}
	return m.secrets.Delete(name)
}

func (m *Module) readKey(keyPath string) ([]byte, error) {
	name, ok := strings.CutPrefix(keyPath, StoredKeyPrefix)
	if !ok {
		return os.ReadFile(keyPath)
	}
	s, err := m.secrets.Get(name)
	if errors.Is(err, secrets.ErrNotFound) {
		return nil, errors.New("the private key is not on this device: import it again")
	}
	return []byte(s), err
}

// keyLabel names a key in error messages.
func keyLabel(keyPath, base string) string {
	if strings.HasPrefix(keyPath, StoredKeyPrefix) {
		return "private key"
	}
	return base
}
