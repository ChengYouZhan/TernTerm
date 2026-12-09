package config

import (
	"path/filepath"
	"testing"
)

func TestSerialPresetPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SerialPreset("COM3"); ok {
		t.Fatal("expected no preset initially")
	}

	want := SerialPreset{
		Baud:      921600,
		DataBits:  8,
		Parity:    "none",
		StopBits:  "1",
		Enter:     "crlf",
		DTR:       false,
		RTS:       true,
		LocalEcho: true,
		Reconnect: true,
	}
	if err := s.SaveSerialPreset("serial:ABC123", want); err != nil {
		t.Fatal(err)
	}

	// Reload from disk and verify exact key + fallback to _last for a new port.
	s2, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s2.SerialPreset("serial:ABC123")
	if !ok || got != want {
		t.Fatalf("SerialPreset(exact) = %+v, %v; want %+v", got, ok, want)
	}
	fallback, ok := s2.SerialPreset("COM9")
	if !ok || fallback != want {
		t.Fatalf("SerialPreset(fallback) = %+v, %v; want %+v", fallback, ok, want)
	}
}
