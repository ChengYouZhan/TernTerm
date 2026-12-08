//go:build windows

package osutil

import (
	"errors"

	"golang.org/x/sys/windows"
)

// OpenDefault opens a file with its associated program. Files with no
// association (e.g. .conf) get Windows' "Open with" picker.
//
// ShellExecute is called directly (not `cmd /c start`), so file names with
// & ^ | etc. can never be interpreted as commands.
func OpenDefault(path string) error {
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	err = windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), file, nil, nil, windows.SW_SHOWNORMAL)
	if err == nil {
		return nil
	}
	// SE_ERR_NOASSOC (31): no program registered for this extension.
	var errno windows.Errno
	if errors.As(err, &errno) && errno == 31 {
		return windows.ShellExecute(0, windows.StringToUTF16Ptr("openas"), file, nil, nil, windows.SW_SHOWNORMAL)
	}
	return err
}
