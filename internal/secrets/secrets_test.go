package secrets

import (
	"os"
	"testing"
)

// Touches the real OS keychain, so it only runs when asked:
//
//	$env:FREEXTERN_KEYCHAIN_TEST=1; go test ./internal/secrets/
func TestKeychainRoundTrip(t *testing.T) {
	if os.Getenv("FREEXTERN_KEYCHAIN_TEST") == "" {
		t.Skip("set FREEXTERN_KEYCHAIN_TEST=1 to test the real OS keychain")
	}
	testStore(t, Keychain{})
}

func TestMemory(t *testing.T) { testStore(t, &Memory{}) }

func testStore(t *testing.T, s Store) {
	const key = "test:roundtrip"
	t.Cleanup(func() { s.Delete(key) })
	if err := s.Set(key, "p@ss 密碼"); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Get(key); err != nil || v != "p@ss 密碼" {
		t.Fatalf("Get = %q, %v", v, err)
	}
	if err := s.Delete(key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(key); err != ErrNotFound {
		t.Fatalf("after delete err = %v", err)
	}
	if err := s.Delete(key); err != nil {
		t.Fatalf("second delete: %v", err)
	}
}
