// Package clipath puts ternterm-cli on the user's PATH for portable (zip)
// installs.
//
// PATH never points at the folder the app was unzipped to: users move that
// folder, and the PATH entry would then point nowhere. Instead the CLI is
// copied to a fixed per-user folder (BinDir) and only that folder goes on
// PATH. Every start of the app re-copies the CLI when it differs, so moving
// the app folder or auto-updating keeps the command working.
package clipath

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// Status is what the Settings dialog shows.
type Status struct {
	// BinDir is the fixed folder the CLI is copied to.
	BinDir string `json:"binDir"`
	// SourceFound is true when ternterm-cli sits next to the running app.
	SourceFound bool `json:"sourceFound"`
	// Installed is true when a copy exists in BinDir.
	Installed bool `json:"installed"`
	// OnPath is true when BinDir is on the user's PATH.
	OnPath bool `json:"onPath"`
	// AppDirOnPath is true when the app's own folder is on PATH (the
	// installer adds it), so no copy is needed.
	AppDirOnPath bool `json:"appDirOnPath"`
	// CanEditPath is false where Ternterm does not edit PATH itself (Linux,
	// macOS: shell start-up files are the user's); see PathHint.
	CanEditPath bool `json:"canEditPath"`
	// PathHint tells the user what to add when BinDir is not on PATH and
	// Ternterm cannot add it.
	PathHint string `json:"pathHint,omitempty"`
}

// pathEnv reads and writes the user's persistent PATH.
type pathEnv interface {
	Get() (string, error)
	Set(string) error
	CanSet() bool
}

// Manager does the work; New fills it for the running app.
type Manager struct {
	binDir  string // fixed folder that goes on PATH
	appDir  string // folder of the running app, where the CLI ships
	cliName string
	env     pathEnv
	goos    string
}

// New returns a Manager for the running executable.
func New() *Manager {
	appDir := ""
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		appDir = filepath.Dir(exe)
	}
	name := "ternterm-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return &Manager{binDir: defaultBinDir(), appDir: appDir, cliName: name, env: userPathEnv{}, goos: runtime.GOOS}
}

func (m *Manager) source() string { return filepath.Join(m.appDir, m.cliName) }
func (m *Manager) target() string { return filepath.Join(m.binDir, m.cliName) }

// Status reports the current state. It never changes anything.
func (m *Manager) Status() Status {
	st := Status{BinDir: m.binDir, CanEditPath: m.env.CanSet()}
	st.SourceFound = isFile(m.source())
	st.Installed = isFile(m.target())
	if p, err := m.env.Get(); err == nil {
		st.OnPath = containsEntry(p, m.binDir, m.goos)
		st.AppDirOnPath = m.appDir != "" && containsEntry(p, m.appDir, m.goos)
	}
	if !st.OnPath && !st.CanEditPath {
		st.PathHint = fmt.Sprintf(`export PATH="%s:$PATH"`, m.binDir)
	}
	return st
}

// Enable copies the CLI into BinDir and adds BinDir to the user's PATH
// where Ternterm can edit it.
func (m *Manager) Enable() (Status, error) {
	if !isFile(m.source()) {
		return m.Status(), fmt.Errorf("%s was not found next to Ternterm (%s)", m.cliName, m.appDir)
	}
	if err := os.MkdirAll(m.binDir, 0o755); err != nil {
		return m.Status(), err
	}
	if err := copyReplacing(m.source(), m.target()); err != nil {
		return m.Status(), err
	}
	if m.env.CanSet() {
		p, err := m.env.Get()
		if err != nil {
			return m.Status(), err
		}
		if !containsEntry(p, m.binDir, m.goos) {
			if err := m.env.Set(addEntry(p, m.binDir, m.goos)); err != nil {
				return m.Status(), fmt.Errorf("add %s to PATH: %w", m.binDir, err)
			}
		}
	}
	return m.Status(), nil
}

// Disable removes BinDir from PATH (where Ternterm added it) and deletes the
// copied CLI. Nothing else in BinDir is touched.
func (m *Manager) Disable() (Status, error) {
	if m.env.CanSet() {
		p, err := m.env.Get()
		if err != nil {
			return m.Status(), err
		}
		if containsEntry(p, m.binDir, m.goos) {
			if err := m.env.Set(removeEntry(p, m.binDir, m.goos)); err != nil {
				return m.Status(), fmt.Errorf("remove %s from PATH: %w", m.binDir, err)
			}
		}
	}
	_ = os.Remove(m.target() + ".old")
	if err := os.Remove(m.target()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return m.Status(), err
	}
	return m.Status(), nil
}

// Sync refreshes the copy in BinDir from the CLI next to the app when they
// differ. It does nothing unless the user enabled the feature (a copy
// exists). Call it on every start.
func (m *Manager) Sync() error {
	if !isFile(m.target()) || !isFile(m.source()) {
		return nil
	}
	same, err := sameContent(m.source(), m.target())
	if err != nil || same {
		return err
	}
	return copyReplacing(m.source(), m.target())
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// copyReplacing copies src over dst. dst may be running (an agent using the
// CLI right now): Windows refuses to overwrite a running .exe but allows
// renaming it, so the old file is moved to dst+".old" first.
func copyReplacing(src, dst string) error {
	tmp := dst + ".new"
	if err := copyFile(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(dst + ".old")
	if isFile(dst) {
		if err := os.Rename(dst, dst+".old"); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Rename(dst+".old", dst)
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(dst + ".old") // fails while the old copy is running; removed next time
	return nil
}

func copyFile(src, dst string) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func sameContent(a, b string) (bool, error) {
	ia, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	ib, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	if ia.Size() != ib.Size() {
		return false, nil
	}
	ha, err := fileHash(a)
	if err != nil {
		return false, err
	}
	hb, err := fileHash(b)
	if err != nil {
		return false, err
	}
	return ha == hb, nil
}

func fileHash(p string) ([32]byte, error) {
	var sum [32]byte
	f, err := os.Open(p)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}
