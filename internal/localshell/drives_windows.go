//go:build windows

package localshell

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// listRootEntries returns available Windows drive letters (e.g. C:\, D:\)
// as directory entries so the user can navigate above a drive root.
func listRootEntries() ([]Entry, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var out []Entry
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := fmt.Sprintf("%c:", 'A'+i)
		root := letter + `\`
		var mtime int64
		if st, err := os.Stat(root); err == nil {
			mtime = st.ModTime().Unix()
		}
		out = append(out, Entry{
			Name:    letter,
			Path:    root,
			Mode:    "drwxr-xr-x",
			ModTime: mtime,
			IsDir:   true,
		})
	}
	return out, nil
}
