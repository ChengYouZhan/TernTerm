// Package plugin is the "plugins" module: it finds plugins, remembers which
// ones the user enabled and which permissions were granted, and hands their
// files to the UI.
//
// A plugin is a folder with plugin.json, a script and an optional style
// sheet. The UI runs each enabled plugin in a sandboxed iframe with no
// network and no access to the app; everything it can do goes through the
// host bridge (frontend/src/plugins/), which checks the granted permissions.
// See docs/plugins.md for the plugin API.
//
// Plugins come from two places:
//   - bundled: the repo's plugins/ folder, embedded in the executable;
//   - user: <config dir>/FreeXtern/plugins/<id>/.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"freextern/internal/config"
)

// Permissions a plugin can ask for.
var Permissions = map[string]string{
	"terminal.read":  "See what is typed into and printed by your terminals",
	"terminal.write": "Type text into a terminal",
	"llm":            "Send prompts to your local LLM server",
	"storage":        "Keep its own settings and data",
	"clipboard":      "Copy text to the clipboard",
	"files.save":     "Offer files for you to save (you pick where)",
}

const maxFileSize = 2 << 20

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

type Manifest struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Main        string   `json:"main"`            // script file, default main.js
	Style       string   `json:"style,omitempty"` // optional CSS file
	Permissions []string `json:"permissions"`
	// Icon is a short text/emoji shown on the plugin's dock tab.
	Icon string `json:"icon,omitempty"`
}

type Info struct {
	Manifest
	Source  string   `json:"source"` // bundled | user
	Enabled bool     `json:"enabled"`
	Granted []string `json:"granted"`
	// Missing lists requested permissions the user has not granted yet
	// (e.g. after an update asked for more); the plugin stays off until then.
	Missing []string `json:"missing,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Bundle is what the UI needs to start a plugin.
type Bundle struct {
	Info
	Script string `json:"script"`
	CSS    string `json:"css"` // contents of Manifest.Style

}

type found struct {
	info Info
	fsys fs.FS // the plugin's own folder
}

type Module struct {
	bundled fs.FS
	userDir string
	dataDir string
	store   *config.Store

	mu     sync.Mutex
	ctx    context.Context
	onStop func()
}

// OnStop registers a hook run when the module is switched off (e.g. cancel
// running LLM requests).
func (m *Module) OnStop(f func()) { m.onStop = f }

// New: bundled is the embedded plugins folder (may be nil), userDir and
// dataDir are on disk.
func New(bundled fs.FS, userDir, dataDir string, store *config.Store) *Module {
	return &Module{bundled: bundled, userDir: userDir, dataDir: dataDir, store: store}
}

func (*Module) ID() string           { return "plugins" }
func (*Module) Name() string         { return "Plugins" }
func (*Module) DefaultEnabled() bool { return true }

func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	return nil
}

func (m *Module) Stop() error {
	m.mu.Lock()
	m.ctx = nil
	m.mu.Unlock()
	if m.onStop != nil {
		m.onStop()
	}
	return nil
}

func (m *Module) running() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return errors.New("plugins are switched off (Modules)")
	}
	return nil
}

// UserDir is where users drop their own plugins.
func (m *Module) UserDir() string { return m.userDir }

// List returns every plugin found, bundled first, then by name.
func (m *Module) List() []Info {
	all := m.scan()
	out := make([]Info, 0, len(all))
	for _, f := range all {
		out = append(out, f.info)
	}
	return out
}

func (m *Module) scan() []found {
	var out []found
	seen := map[string]bool{}
	add := func(src string, root fs.FS) {
		if root == nil {
			return
		}
		dirs, err := fs.ReadDir(root, ".")
		if err != nil {
			return
		}
		for _, d := range dirs {
			if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
				continue
			}
			sub, _ := fs.Sub(root, d.Name())
			info := m.read(sub, d.Name())
			info.Source = src
			if info.Error == "" && seen[info.ID] {
				info.Error = fmt.Sprintf("another plugin already uses the id %q", info.ID)
				info.ID = src + ":" + d.Name()
			}
			if info.Error != "" {
				info.Enabled = false
			}
			seen[info.ID] = true
			out = append(out, found{info: info, fsys: sub})
		}
	}
	add("bundled", m.bundled)
	if m.userDir != "" {
		add("user", os.DirFS(m.userDir))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].info.Source != out[j].info.Source {
			return out[i].info.Source == "bundled"
		}
		return strings.ToLower(out[i].info.Name) < strings.ToLower(out[j].info.Name)
	})
	return out
}

// read parses and checks one plugin folder; problems end up in Info.Error.
func (m *Module) read(fsys fs.FS, dirName string) Info {
	info := Info{Manifest: Manifest{ID: dirName, Name: dirName}}
	b, err := fs.ReadFile(fsys, "plugin.json")
	if err != nil {
		info.Error = "plugin.json missing"
		return info
	}
	if err := json.Unmarshal(b, &info.Manifest); err != nil {
		info.Error = "plugin.json: " + err.Error()
		return info
	}
	if info.Main == "" {
		info.Main = "main.js"
	}
	if info.Name == "" {
		info.Name = info.ID
	}
	switch {
	case !validID.MatchString(info.ID):
		info.Error = "invalid id (use lowercase letters, digits and -)"
	case !safeFile(info.Main) || (info.Style != "" && !safeFile(info.Style)):
		info.Error = "main/style must be files inside the plugin folder"
	}
	for _, p := range info.Permissions {
		if _, ok := Permissions[p]; !ok && info.Error == "" {
			info.Error = fmt.Sprintf("unknown permission %q", p)
		}
	}
	st := m.store.Plugin(info.ID)
	for _, p := range st.Granted {
		if slices.Contains(info.Permissions, p) {
			info.Granted = append(info.Granted, p)
		}
	}
	for _, p := range info.Permissions {
		if !slices.Contains(info.Granted, p) {
			info.Missing = append(info.Missing, p)
		}
	}
	info.Enabled = st.Enabled && len(info.Missing) == 0
	if info.Granted == nil {
		info.Granted = []string{}
	}
	return info
}

func safeFile(name string) bool {
	return name == path.Clean(name) && !path.IsAbs(name) && !strings.HasPrefix(name, "..") && !strings.Contains(name, `\`)
}

func (m *Module) find(id string) (found, error) {
	for _, f := range m.scan() {
		if f.info.ID == id {
			if f.info.Error != "" {
				return f, errors.New(f.info.Error)
			}
			return f, nil
		}
	}
	return found{}, fmt.Errorf("no plugin %q", id)
}

// Enable switches a plugin on with the given permissions, which must cover
// everything its manifest asks for (the UI shows them to the user first).
func (m *Module) Enable(id string, grant []string) (Info, error) {
	f, err := m.find(id)
	if err != nil {
		return Info{}, err
	}
	for _, p := range f.info.Permissions {
		if !slices.Contains(grant, p) {
			return Info{}, fmt.Errorf("permission %q was not granted", p)
		}
	}
	granted := slices.DeleteFunc(slices.Clone(grant), func(p string) bool { return !slices.Contains(f.info.Permissions, p) })
	if err := m.store.SetPlugin(id, config.PluginState{Enabled: true, Granted: granted}); err != nil {
		return Info{}, err
	}
	f, err = m.find(id)
	return f.info, err
}

// Disable switches a plugin off and forgets its permissions.
func (m *Module) Disable(id string) error {
	return m.store.SetPlugin(id, config.PluginState{})
}

// Load returns an enabled plugin's files for the UI to start it.
func (m *Module) Load(id string) (Bundle, error) {
	if err := m.running(); err != nil {
		return Bundle{}, err
	}
	f, err := m.find(id)
	if err != nil {
		return Bundle{}, err
	}
	if !f.info.Enabled {
		return Bundle{}, fmt.Errorf("plugin %q is not enabled", id)
	}
	b := Bundle{Info: f.info}
	if b.Script, err = readSmall(f.fsys, f.info.Main); err != nil {
		return Bundle{}, err
	}
	if f.info.Style != "" {
		if b.CSS, err = readSmall(f.fsys, f.info.Style); err != nil {
			return Bundle{}, err
		}
	}
	return b, nil
}

func readSmall(fsys fs.FS, name string) (string, error) {
	st, err := fs.Stat(fsys, name)
	if err != nil {
		return "", err
	}
	if st.Size() > maxFileSize {
		return "", fmt.Errorf("%s is larger than 2 MB", name)
	}
	b, err := fs.ReadFile(fsys, name)
	return string(b), err
}

// allowed checks that plugin id is on and was granted perm (the UI checks
// too; this is the backend's own guard for calls that touch disk).
func (m *Module) allowed(id, perm string) error {
	if err := m.running(); err != nil {
		return err
	}
	f, err := m.find(id)
	if err != nil {
		return err
	}
	if !f.info.Enabled || !slices.Contains(f.info.Granted, perm) {
		return fmt.Errorf("plugin %q has no %q permission", id, perm)
	}
	return nil
}

func (m *Module) dataFile(id string) string { return filepath.Join(m.dataDir, id+".json") }

// StorageGet returns all of a plugin's saved values.
func (m *Module) StorageGet(id string) (map[string]json.RawMessage, error) {
	if err := m.allowed(id, "storage"); err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	b, err := os.ReadFile(m.dataFile(id))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(b, &out)
}

// StorageSet saves one value (JSON); a null value deletes the key.
func (m *Module) StorageSet(id, key string, value json.RawMessage) error {
	if err := m.allowed(id, "storage"); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	all := map[string]json.RawMessage{}
	if b, err := os.ReadFile(m.dataFile(id)); err == nil {
		json.Unmarshal(b, &all)
	}
	if len(value) == 0 || string(value) == "null" {
		delete(all, key)
	} else {
		if !json.Valid(value) {
			return errors.New("value is not valid JSON")
		}
		all[key] = value
	}
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	if len(b) > maxFileSize {
		return errors.New("plugin storage is limited to 2 MB")
	}
	if err := os.MkdirAll(m.dataDir, 0o755); err != nil {
		return err
	}
	tmp := m.dataFile(id) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.dataFile(id))
}

// CheckSave guards the "files.save" permission before the app shows a save dialog.
func (m *Module) CheckSave(id string) error { return m.allowed(id, "files.save") }

// CheckLLM guards the "llm" permission.
func (m *Module) CheckLLM(id string) error { return m.allowed(id, "llm") }
