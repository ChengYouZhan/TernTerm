package secrets

import (
	"log"
	"os"
)

// Status tells the UI where passwords go and whether it must ask for the
// master password.
type Status struct {
	Backend     string `json:"backend"` // "keychain" | "vault"
	Locked      bool   `json:"locked"`
	Initialized bool   `json:"initialized"` // vault file exists (false: unlocking creates it)
}

// Auto uses the OS keychain when it works, otherwise the master-password
// vault. The choice is made once at startup by a write/read/delete probe.
// TERNTERM_SECRETS=vault forces the vault (for testing on a desktop).
type Auto struct {
	Store
	vault *Vault
}

func NewAuto(vaultPath string, keychain Store) *Auto {
	a := &Auto{vault: NewVault(vaultPath)}
	// keychainAvailable comes first: on macOS the probe itself would pop up
	// a dialog when the user has no keychain (see keychain_darwin.go).
	if os.Getenv("TERNTERM_SECRETS") != "vault" && keychainAvailable() && probe(keychain) {
		a.Store = keychain
	} else {
		log.Printf("secrets: OS keychain not available, using master-password vault %s", vaultPath)
		a.Store = a.vault
	}
	return a
}

func probe(s Store) bool {
	const k = "ternterm:probe"
	if err := s.Set(k, "1"); err != nil {
		return false
	}
	v, err := s.Get(k)
	s.Delete(k)
	return err == nil && v == "1"
}

func (a *Auto) Status() Status {
	if a.Store != Store(a.vault) {
		return Status{Backend: "keychain"}
	}
	return Status{Backend: "vault", Locked: a.vault.Locked(), Initialized: a.vault.Exists()}
}

// Unlock opens (or creates) the vault. With the keychain it is a no-op.
func (a *Auto) Unlock(password string) error {
	if a.Store != Store(a.vault) {
		return nil
	}
	return a.vault.Unlock(password)
}
