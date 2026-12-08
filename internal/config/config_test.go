package config

import (
	"path/filepath"
	"testing"
)

func TestUIDefaultsAndClamp(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	s, err := OpenPath(p)
	if err != nil {
		t.Fatal(err)
	}
	got := s.UI()
	if got.FontSize != DefaultFontSize || got.DockWidth != DefaultDockWidth || got.SidebarWidth != DefaultSidebarWidth {
		t.Fatalf("defaults = %+v", got)
	}
	if err := s.SetUI(UIConfig{FontSize: 99, DockWidth: 100, SidebarWidth: 420}); err != nil {
		t.Fatal(err)
	}
	// Reload from disk to verify persistence and clamping.
	s2, err := OpenPath(p)
	if err != nil {
		t.Fatal(err)
	}
	got2 := s2.UI()
	if got2.FontSize != MaxFontSize || got2.DockWidth != 240 || got2.SidebarWidth != 420 {
		t.Fatalf("after reload = %+v", got2)
	}
}
