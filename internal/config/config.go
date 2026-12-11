// Package config loads and saves the user's Ternterm settings
// (<UserConfigDir>/Ternterm/config.json).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Config struct {
	// Modules maps a module ID to whether it is enabled.
	// Modules missing from the map use their own default.
	Modules map[string]bool `json:"modules"`
	// Shell overrides the default local shell (empty = auto-detect).
	Shell string `json:"shell,omitempty"`
	// SSH holds saved SSH connections. Passwords are never stored here.
	SSH []SSHProfile `json:"ssh,omitempty"`
	// SSHDraft is the "new SSH session" form the user closed before
	// finishing it, restored the next time the form opens. Like profiles,
	// it never holds a password or key passphrase.
	SSHDraft *SSHProfile `json:"sshDraft,omitempty"`
	// Serial holds remembered serial port settings keyed by device ID (or "_last").
	Serial map[string]SerialPreset `json:"serial,omitempty"`
	// Plugins holds each plugin's on/off state and the permissions the user
	// granted it. Plugins missing from the map are off.
	Plugins map[string]PluginState `json:"plugins,omitempty"`
	// LLM is the local language model server used by plugins.
	LLM LLMConfig `json:"llm"`
	// UI holds appearance and layout preferences (font size, panel widths).
	UI UIConfig `json:"ui,omitempty"`
}

// UIConfig stores user-adjustable UI preferences. Zero values fall back to
// built-in defaults in Store.UI().
type UIConfig struct {
	FontSize     int    `json:"fontSize,omitempty"`
	DockWidth    int    `json:"dockWidth,omitempty"`
	SidebarWidth int    `json:"sidebarWidth,omitempty"`
	Language     string `json:"language,omitempty"`
	Theme        string `json:"theme,omitempty"`
}

const (
	DefaultFontSize     = 14
	MinFontSize         = 8
	MaxFontSize         = 32
	DefaultDockWidth    = 380
	DefaultSidebarWidth = 280
)

type PluginState struct {
	Enabled bool     `json:"enabled"`
	Granted []string `json:"granted,omitempty"`
}

// LLMConfig points at an OpenAI-compatible server (Ollama, LM Studio,
// llama.cpp, vLLM...). An API key, if any, lives in the secret store.
type LLMConfig struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	// Think controls reasoning effort for reasoning models: "" (auto), "off", "low", "medium", "high".
	Think string `json:"think,omitempty"`
}

type SerialPreset struct {
	Baud      int    `json:"baud"`
	DataBits  int    `json:"dataBits"`
	Parity    string `json:"parity"`
	StopBits  string `json:"stopBits"`
	Enter     string `json:"enter"`
	DTR       bool   `json:"dtr"`
	RTS       bool   `json:"rts"`
	LocalEcho bool   `json:"localEcho,omitempty"`
	Reconnect bool   `json:"reconnect"`
}

type ForwardRule struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	Kind       string `json:"kind"` // local | remote | dynamic
	BindHost   string `json:"bindHost,omitempty"`
	BindPort   int    `json:"bindPort"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	AutoStart  bool   `json:"autoStart,omitempty"`
}

type SSHProfile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	User    string `json:"user"`
	Auth    string `json:"auth"` // password | key
	KeyPath string `json:"keyPath,omitempty"`
	// ProxyCommand, when non-empty, runs a local command whose stdin/stdout
	// carry the SSH stream (e.g. "cloudflared access ssh --hostname %h").
	ProxyCommand string `json:"proxyCommand,omitempty"`
	// HasPassword says a password for this profile is in the OS keychain.
	HasPassword bool `json:"hasPassword,omitempty"`
	// Group puts the profile under a collapsible folder in the sidebar.
	Group string `json:"group,omitempty"`
	// Tags are optional labels used for filtering and badges.
	Tags []string `json:"tags,omitempty"`
	// Forwards holds saved port-forwarding rules for this SSH profile.
	Forwards []ForwardRule `json:"forwards,omitempty"`
}

type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

// Open loads the config from the default location, creating defaults if absent.
func Open() (*Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return openIn(dir)
}

func OpenPath(path string) (*Store, error) {
	s := &Store{path: path, cfg: Config{Modules: map[string]bool{}}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.cfg); err != nil {
		return nil, err
	}
	if s.cfg.Modules == nil {
		s.cfg.Modules = map[string]bool{}
	}
	return s, nil
}

// ModuleEnabled reports the stored state, or def if the module was never toggled.
func (s *Store) ModuleEnabled(id string, def bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.cfg.Modules[id]; ok {
		return v
	}
	return def
}

func (s *Store) SetModuleEnabled(id string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Modules[id] = on
	return s.saveLocked()
}

func (s *Store) Shell() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Shell
}

// Dir is the folder holding config.json (also used for known_hosts).
func (s *Store) Dir() string { return filepath.Dir(s.path) }

func (s *Store) SSHProfiles() []SSHProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SSHProfile(nil), s.cfg.SSH...)
}

// SaveSSHProfile inserts or replaces (by ID) a profile; an empty ID gets one.
func (s *Store) SaveSSHProfile(p SSHProfile) (SSHProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID == "" {
		p.ID = fmt.Sprintf("ssh-%d", time.Now().UnixNano())
	}
	replaced := false
	for i := range s.cfg.SSH {
		if s.cfg.SSH[i].ID == p.ID {
			s.cfg.SSH[i] = p
			replaced = true
		}
	}
	if !replaced {
		s.cfg.SSH = append(s.cfg.SSH, p)
	}
	return p, s.saveLocked()
}

// SSHDraft returns the unfinished "new SSH session" form, if one was kept.
func (s *Store) SSHDraft() (SSHProfile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.SSHDraft == nil {
		return SSHProfile{}, false
	}
	return *s.cfg.SSHDraft, true
}

// SetSSHDraft keeps an unfinished "new SSH session" form. A draft is not a
// profile yet, so its ID and HasPassword are cleared.
func (s *Store) SetSSHDraft(p SSHProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.ID = ""
	p.HasPassword = false
	s.cfg.SSHDraft = &p
	return s.saveLocked()
}

// ClearSSHDraft forgets the kept form (no-op without one).
func (s *Store) ClearSSHDraft() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.SSHDraft == nil {
		return nil
	}
	s.cfg.SSHDraft = nil
	return s.saveLocked()
}

func (s *Store) DeleteSSHProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.cfg.SSH[:0]
	for _, p := range s.cfg.SSH {
		if p.ID != id {
			out = append(out, p)
		}
	}
	s.cfg.SSH = out
	return s.saveLocked()
}

// SerialPreset returns the saved preset for key, falling back to "_last".
func (s *Store) SerialPreset(key string) (SerialPreset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Serial == nil {
		return SerialPreset{}, false
	}
	if key != "" {
		if p, ok := s.cfg.Serial[key]; ok {
			return p, true
		}
	}
	if p, ok := s.cfg.Serial["_last"]; ok {
		return p, true
	}
	return SerialPreset{}, false
}

// SaveSerialPreset stores the settings for key and updates "_last" as the
// default for newly seen ports.
func (s *Store) SaveSerialPreset(key string, p SerialPreset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Serial == nil {
		s.cfg.Serial = map[string]SerialPreset{}
	}
	if key != "" {
		s.cfg.Serial[key] = p
	}
	s.cfg.Serial["_last"] = p
	return s.saveLocked()
}

func (s *Store) Plugin(id string) PluginState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Plugins[id]
}

func (s *Store) SetPlugin(id string, st PluginState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.Plugins == nil {
		s.cfg.Plugins = map[string]PluginState{}
	}
	s.cfg.Plugins[id] = st
	return s.saveLocked()
}

func (s *Store) LLM() LLMConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.LLM
}

func (s *Store) SetLLM(c LLMConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.LLM = c
	return s.saveLocked()
}

func clampInt(v, min, max, def int) int {
	if v == 0 {
		return def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func normalizeTheme(raw string) string {
	if raw == "light" {
		return "light"
	}
	return "dark"
}

func (s *Store) UI() UIConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return UIConfig{
		FontSize:     clampInt(s.cfg.UI.FontSize, MinFontSize, MaxFontSize, DefaultFontSize),
		DockWidth:    clampInt(s.cfg.UI.DockWidth, 240, 1200, DefaultDockWidth),
		SidebarWidth: clampInt(s.cfg.UI.SidebarWidth, 180, 640, DefaultSidebarWidth),
		Language:     s.cfg.UI.Language,
		Theme:        normalizeTheme(s.cfg.UI.Theme),
	}
}

func (s *Store) SetUI(c UIConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.UI = UIConfig{
		FontSize:     clampInt(c.FontSize, MinFontSize, MaxFontSize, DefaultFontSize),
		DockWidth:    clampInt(c.DockWidth, 240, 1200, DefaultDockWidth),
		SidebarWidth: clampInt(c.SidebarWidth, 180, 640, DefaultSidebarWidth),
		Language:     c.Language,
		Theme:        normalizeTheme(c.Theme),
	}
	return s.saveLocked()
}

// Snapshot returns a copy of the current config for export/backup.
func (s *Store) Snapshot() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.cfg
	cp.SSH = append([]SSHProfile(nil), s.cfg.SSH...)
	cp.Serial = map[string]SerialPreset{}
	for k, v := range s.cfg.Serial {
		cp.Serial[k] = v
	}
	cp.Modules = map[string]bool{}
	for k, v := range s.cfg.Modules {
		cp.Modules[k] = v
	}
	return cp
}

// ImportSSH merges or replaces saved SSH profiles (never importing passwords).
func (s *Store) ImportSSH(list []SSHProfile, merge bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !merge {
		s.cfg.SSH = nil
	}
	byID := map[string]int{}
	for i, p := range s.cfg.SSH {
		byID[p.ID] = i
	}
	for _, p := range list {
		p.HasPassword = false
		if p.ID == "" {
			p.ID = fmt.Sprintf("ssh-%d", time.Now().UnixNano())
		}
		if idx, ok := byID[p.ID]; ok {
			p.HasPassword = s.cfg.SSH[idx].HasPassword
			s.cfg.SSH[idx] = p
		} else {
			byID[p.ID] = len(s.cfg.SSH)
			s.cfg.SSH = append(s.cfg.SSH, p)
		}
	}
	return s.saveLocked()
}

// ImportSerialPresets merges or replaces saved serial presets.
func (s *Store) ImportSerialPresets(presets map[string]SerialPreset, merge bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !merge || s.cfg.Serial == nil {
		s.cfg.Serial = map[string]SerialPreset{}
	}
	for k, v := range presets {
		s.cfg.Serial[k] = v
	}
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
