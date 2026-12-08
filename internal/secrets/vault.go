package secrets

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

var (
	// ErrLocked: the vault needs the master password first (UI shows the unlock prompt).
	ErrLocked = errors.New("secrets vault is locked")
	// ErrWrongPassword: the master password does not open the vault.
	ErrWrongPassword = errors.New("wrong master password")
)

// Vault is a password-encrypted file, used where no OS keychain exists
// (headless Linux, minimal desktops, WSL).
//
// The encryption key is derived from the master password with Argon2id and
// is never written to disk, so there is no "where do I keep the key" problem:
// without the master password the file is useless. The secrets are sealed
// with XChaCha20-Poly1305 (authenticated: tampering is detected).
type Vault struct {
	path string

	mu   sync.Mutex
	key  []byte // nil while locked
	salt []byte
	kdf  kdfParams
	data map[string]string
}

type kdfParams struct {
	Alg     string `json:"alg"` // argon2id
	Salt    []byte `json:"salt"`
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory"` // KiB
	Threads uint8  `json:"threads"`
}

type vaultFile struct {
	Version int       `json:"version"`
	KDF     kdfParams `json:"kdf"`
	Data    []byte    `json:"data"` // nonce || ciphertext of the JSON map
}

func NewVault(path string) *Vault { return &Vault{path: path} }

// Exists reports whether a vault file was already created.
func (v *Vault) Exists() bool {
	_, err := os.Stat(v.path)
	return err == nil
}

func (v *Vault) Locked() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.key == nil
}

// Unlock opens the vault with the master password, or creates a new vault
// protected by it if none exists yet.
func (v *Vault) Unlock(password string) error {
	if password == "" {
		return errors.New("master password must not be empty")
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	b, err := os.ReadFile(v.path)
	if errors.Is(err, fs.ErrNotExist) {
		salt := make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return err
		}
		v.kdf = kdfParams{Alg: "argon2id", Salt: salt, Time: 3, Memory: 64 * 1024, Threads: 4}
		v.key = derive(password, v.kdf)
		v.data = map[string]string{}
		return v.saveLocked()
	}
	if err != nil {
		return err
	}
	var f vaultFile
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("vault file is corrupt: %w", err)
	}
	if f.KDF.Alg != "argon2id" {
		return fmt.Errorf("unsupported vault KDF %q", f.KDF.Alg)
	}
	key := derive(password, f.KDF)
	plain, err := open(key, f.Data)
	if err != nil {
		return ErrWrongPassword
	}
	data := map[string]string{}
	if err := json.Unmarshal(plain, &data); err != nil {
		return fmt.Errorf("vault contents are corrupt: %w", err)
	}
	v.key, v.kdf, v.data = key, f.KDF, data
	return nil
}

// Lock forgets the key and the decrypted secrets.
func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i := range v.key {
		v.key[i] = 0
	}
	v.key, v.data = nil, nil
}

func (v *Vault) Get(key string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		return "", ErrLocked
	}
	s, ok := v.data[key]
	if !ok {
		return "", ErrNotFound
	}
	return s, nil
}

func (v *Vault) Set(key, value string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		return ErrLocked
	}
	v.data[key] = value
	return v.saveLocked()
}

func (v *Vault) Delete(key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == nil {
		// Nothing can be read without unlocking, and refusing would block
		// deleting a saved session; the stale entry is harmless and goes
		// away on the next write.
		return nil
	}
	if _, ok := v.data[key]; !ok {
		return nil
	}
	delete(v.data, key)
	return v.saveLocked()
}

func (v *Vault) saveLocked() error {
	plain, err := json.Marshal(v.data)
	if err != nil {
		return err
	}
	sealed, err := seal(v.key, plain)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(vaultFile{Version: 1, KDF: v.kdf, Data: sealed}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(v.path), 0o700); err != nil {
		return err
	}
	tmp := v.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, v.path)
}

func derive(password string, k kdfParams) []byte {
	return argon2.IDKey([]byte(password), k.Salt, k.Time, k.Memory, k.Threads, chacha20poly1305.KeySize)
}

func seal(key, plain []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plain)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, nil), nil
}

func open(key, sealed []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], nil)
}
