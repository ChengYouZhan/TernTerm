//go:build windows

package clipath

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// defaultBinDir is %LOCALAPPDATA%\Ternterm\bin.
func defaultBinDir() string {
	base, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "Ternterm", "bin")
}

// userPathEnv edits the per-user PATH in HKCU\Environment, the same value the
// "Edit environment variables for your account" dialog changes. No admin
// rights are needed.
type userPathEnv struct{}

func (userPathEnv) CanSet() bool { return true }

func (userPathEnv) Get() (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	v, _, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return v, err
}

func (userPathEnv) Set(v string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	// Keep REG_EXPAND_SZ when the value was one or still holds %VAR%
	// references; writing REG_SZ would stop Windows from expanding them.
	_, typ, err := k.GetStringValue("Path")
	if err == nil && typ == registry.EXPAND_SZ || strings.Contains(v, "%") {
		err = k.SetExpandStringValue("Path", v)
	} else {
		err = k.SetStringValue("Path", v)
	}
	if err != nil {
		return err
	}
	broadcastEnvironmentChange()
	return nil
}

var procSendMessageTimeout = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

// broadcastEnvironmentChange tells Explorer and other programs that the user
// environment changed, so terminals opened afterwards see the new PATH.
// Terminals that are already open keep their old PATH.
func broadcastEnvironmentChange() {
	const (
		hwndBroadcast    = 0xffff
		wmSettingChange  = 0x001A
		smtoAbortIfHung  = 0x0002
		timeoutMillisecs = 3000
	)
	env, _ := windows.UTF16PtrFromString("Environment")
	var result uintptr
	_, _, _ = procSendMessageTimeout.Call(hwndBroadcast, wmSettingChange, 0,
		uintptr(unsafe.Pointer(env)), smtoAbortIfHung, timeoutMillisecs, uintptr(unsafe.Pointer(&result)))
}
