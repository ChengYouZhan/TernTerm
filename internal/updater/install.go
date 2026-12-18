package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// swap is one file to install: src (extracted in a temp folder) goes to dst.
type swap struct{ src, dst string }

// installFiles puts every src at its dst. An existing dst is first renamed to
// dst+".old": Windows lets a running .exe (the app itself, or a CLI an agent is
// using right now) be renamed but not overwritten. If any step fails, the
// files already installed are removed and the old ones put back, so the app
// and the CLI never end up on different versions.
func installFiles(swaps []swap) error {
	type installed struct {
		dst    string
		hadOld bool
	}
	var done []installed
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = os.Remove(done[i].dst)
			if done[i].hadOld {
				_ = os.Rename(done[i].dst+".old", done[i].dst)
			}
		}
	}
	for _, s := range swaps {
		old := s.dst + ".old"
		_ = os.Remove(old) // left over from the previous update
		hadOld := false
		if _, err := os.Stat(s.dst); err == nil {
			if err := os.Rename(s.dst, old); err != nil {
				rollback()
				return fmt.Errorf("back up %s: %w", filepath.Base(s.dst), err)
			}
			hadOld = true
		} else if !errors.Is(err, os.ErrNotExist) {
			rollback()
			return err
		}
		if err := copyFile(s.src, s.dst, 0o755); err != nil {
			if hadOld {
				_ = os.Rename(old, s.dst)
			}
			rollback()
			return fmt.Errorf("install %s: %w", filepath.Base(s.dst), err)
		}
		done = append(done, installed{dst: s.dst, hadOld: hadOld})
	}
	return nil
}

// CleanupOldBinaries removes the ".old" copies an earlier update left next to
// the running app. They cannot be deleted during the update itself because
// the old process is still running from one of them. Errors are ignored: a
// file still in use is removed on a later start.
func CleanupOldBinaries() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	cleanupOldIn(filepath.Dir(exe))
}

func cleanupOldIn(dir string) {
	for _, goos := range []string{"windows", "linux"} {
		gui, cli := binaryNames(goos)
		_ = os.Remove(filepath.Join(dir, gui+".old"))
		_ = os.Remove(filepath.Join(dir, cli+".old"))
	}
}
