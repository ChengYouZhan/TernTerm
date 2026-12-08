package config

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

const (
	// appDir is the app's folder under the user config dir.
	appDir = "Ternterm"
	// legacyAppDir is the folder used before the app was renamed from
	// FreeXtern to Ternterm.
	legacyAppDir = "FreeXtern"
)

// openIn opens <base>/Ternterm/config.json, first copying the settings of
// the old FreeXtern folder over if this is the first run after the rename.
func openIn(base string) (*Store, error) {
	if err := migrateLegacy(base); err != nil {
		// Not fatal: the app still starts, with default settings.
		log.Printf("config: could not copy settings from %s: %v", filepath.Join(base, legacyAppDir), err)
	}
	return OpenPath(filepath.Join(base, appDir, "config.json"))
}

// migrateLegacy copies <base>/FreeXtern (config.json, known_hosts,
// vault.json, plugins, plugin data) to <base>/Ternterm when the new folder
// doesn't exist yet. It copies rather than moves so an old FreeXtern build
// keeps working, and copies into a temporary folder renamed at the end, so
// an interrupted copy is never mistaken for a finished one.
func migrateLegacy(base string) error {
	dst := filepath.Join(base, appDir)
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		return nil // already migrated, or a fresh Ternterm folder exists
	}
	src := filepath.Join(base, legacyAppDir)
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return nil // nothing to migrate
	}
	tmp := dst + ".migrating"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := copyTree(src, tmp); err != nil {
		os.RemoveAll(tmp)
		return err
	}
	log.Printf("config: copied settings from %s to %s", src, dst)
	return os.Rename(tmp, dst)
}

// copyTree copies regular files and folders, keeping file permissions (the
// vault is 0600). Symlinks and other special files are skipped.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case d.Type().IsRegular():
			return copyFile(p, target)
		default:
			return nil
		}
	})
}

func copyFile(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
