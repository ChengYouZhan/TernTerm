// Package mobile is the gomobile binding for the Android app. gomobile only
// supports simple types in exported signatures, so this stays a thin wrapper
// around internal/mobilecore. Build it with scripts/android-core.sh.
package mobile

import "ternterm/internal/mobilecore"

// Host is implemented in Kotlin (android/app/src/main/java/.../TerntermApp.kt).
type Host interface {
	Emit(name, payload string)
	OpenURL(url string) error
	SetActive(n int)
	Seal(plain []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

type Core struct{ c *mobilecore.Core }

// Start opens the app's data in dir and starts the modules.
func Start(dir string, host Host) (*Core, error) {
	c, err := mobilecore.New(dir, host)
	if err != nil {
		return nil, err
	}
	return &Core{c}, nil
}

// Call runs a method; see mobilecore.Core.Call.
func (c *Core) Call(method, args string) string { return c.c.Call(method, args) }

// Stop ends every session.
func (c *Core) Stop() { c.c.Close() }
