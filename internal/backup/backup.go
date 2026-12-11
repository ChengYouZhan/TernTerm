// Package backup exports and imports Ternterm settings, SSH profiles (without
// passwords), serial presets, triggers, macros, and favorite commands as a
// single portable JSON file.
package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"ternterm/internal/config"
	"ternterm/internal/history"
	"ternterm/internal/macro"
	"ternterm/internal/trigger"
	"ternterm/internal/version"
)

const SchemaVersion = 1

type Bundle struct {
	SchemaVersion    int                            `json:"schemaVersion"`
	AppVersion       string                         `json:"appVersion"`
	ExportedAt       string                         `json:"exportedAt"`
	SSHProfiles      []config.SSHProfile            `json:"sshProfiles,omitempty"`
	SerialPresets    map[string]config.SerialPreset `json:"serialPresets,omitempty"`
	Triggers         []trigger.Rule                 `json:"triggers,omitempty"`
	Macros           []macro.Macro                  `json:"macros,omitempty"`
	HistoryFavorites map[string][]string            `json:"historyFavorites,omitempty"`
	UI               config.UIConfig                `json:"ui,omitempty"`
}

type Summary struct {
	SSHCount      int `json:"sshCount"`
	TriggerCount  int `json:"triggerCount"`
	MacroCount    int `json:"macroCount"`
	FavoriteCount int `json:"favoriteCount"`
}

type Service struct {
	store   *config.Store
	trigger *trigger.Module
	macro   *macro.Module
	history *history.Module
}

func New(store *config.Store, trig *trigger.Module, mac *macro.Module, hist *history.Module) *Service {
	return &Service{store: store, trigger: trig, macro: mac, history: hist}
}

// Export builds a sanitized Bundle (passwords are never included).
func (s *Service) Export() Bundle {
	snap := s.store.Snapshot()
	for i := range snap.SSH {
		snap.SSH[i].HasPassword = false
	}
	b := Bundle{
		SchemaVersion: SchemaVersion,
		AppVersion:    version.Current().Version,
		ExportedAt:    time.Now().UTC().Format(time.RFC3339),
		SSHProfiles:   snap.SSH,
		SerialPresets: snap.Serial,
		UI:            snap.UI,
	}
	if s.trigger != nil {
		b.Triggers = s.trigger.List()
	}
	if s.macro != nil {
		b.Macros = s.macro.List()
	}
	if s.history != nil {
		b.HistoryFavorites = s.history.ExportFavorites()
	}
	return b
}

// ExportToFile writes the backup bundle to path.
func (s *Service) ExportToFile(path string) error {
	raw, err := json.MarshalIndent(s.Export(), "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// ImportFromFile reads and applies a backup bundle from path.
func (s *Service) ImportFromFile(path string, merge bool) (Summary, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Summary{}, err
	}
	var b Bundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return Summary{}, fmt.Errorf("invalid backup JSON: %w", err)
	}
	if b.SchemaVersion <= 0 || b.SchemaVersion > SchemaVersion {
		return Summary{}, errors.New("unsupported backup schema version")
	}
	return s.Apply(b, merge)
}

// Apply writes the bundle contents into Ternterm's stores.
func (s *Service) Apply(b Bundle, merge bool) (Summary, error) {
	var sum Summary
	if b.SSHProfiles != nil || !merge {
		if err := s.store.ImportSSH(b.SSHProfiles, merge); err != nil {
			return sum, err
		}
		sum.SSHCount = len(b.SSHProfiles)
	}
	if len(b.SerialPresets) > 0 || !merge {
		if err := s.store.ImportSerialPresets(b.SerialPresets, merge); err != nil {
			return sum, err
		}
	}
	if b.UI != (config.UIConfig{}) {
		if err := s.store.SetUI(b.UI); err != nil {
			return sum, err
		}
	}
	if s.trigger != nil && (b.Triggers != nil || !merge) {
		if err := s.trigger.ReplaceAll(b.Triggers, merge); err != nil {
			return sum, err
		}
		sum.TriggerCount = len(b.Triggers)
	}
	if s.macro != nil && (b.Macros != nil || !merge) {
		if err := s.macro.ReplaceAll(b.Macros, merge); err != nil {
			return sum, err
		}
		sum.MacroCount = len(b.Macros)
	}
	if s.history != nil && len(b.HistoryFavorites) > 0 {
		if err := s.history.ImportFavorites(b.HistoryFavorites, merge); err != nil {
			return sum, err
		}
		for _, cmds := range b.HistoryFavorites {
			sum.FavoriteCount += len(cmds)
		}
	}
	return sum, nil
}
