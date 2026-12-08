package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"freextern/internal/config"
)

func newModule(t *testing.T, bundled fstest.MapFS, user map[string]string) *Module {
	t.Helper()
	dir := t.TempDir()
	store, err := config.OpenPath(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	userDir := filepath.Join(dir, "plugins")
	for name, body := range user {
		p := filepath.Join(userDir, filepath.FromSlash(name))
		mustWrite(t, p, body)
	}
	m := New(bundled, userDir, filepath.Join(dir, "plugin-data"), store)
	m.Start(context.Background())
	return m
}

func TestEnablePermissionsAndLoad(t *testing.T) {
	bundled := fstest.MapFS{
		"hello/plugin.json": {Data: []byte(`{"id":"hello","name":"Hello","permissions":["storage","llm"]}`)},
		"hello/main.js":     {Data: []byte(`fx.ui.notify("hi")`)},
		"bad/plugin.json":   {Data: []byte(`{"id":"bad","permissions":["root"]}`)},
		"esc/plugin.json":   {Data: []byte(`{"id":"esc","main":"../../secret.js"}`)},
	}
	m := newModule(t, bundled, map[string]string{
		// A user plugin may not take over a bundled plugin's id (and permissions).
		"evil/plugin.json": `{"id":"hello","permissions":[]}`,
	})
	byID := map[string]Info{}
	for _, p := range m.List() {
		byID[p.ID] = p
	}
	if h := byID["hello"]; h.Enabled || h.Source != "bundled" || len(h.Missing) != 2 {
		t.Fatalf("hello = %+v", h)
	}
	if !strings.Contains(byID["bad"].Error, "unknown permission") || !strings.Contains(byID["esc"].Error, "inside the plugin folder") {
		t.Fatalf("bad/esc = %+v / %+v", byID["bad"], byID["esc"])
	}
	if e := byID["user:evil"]; !strings.Contains(e.Error, "already uses the id") {
		t.Fatalf("duplicate id = %+v", e)
	}

	if _, err := m.Load("hello"); err == nil {
		t.Fatal("loaded a disabled plugin")
	}
	if _, err := m.Enable("hello", []string{"storage"}); err == nil {
		t.Fatal("enabled without all permissions")
	}
	info, err := m.Enable("hello", []string{"storage", "llm", "terminal.write"})
	if err != nil || !info.Enabled || len(info.Granted) != 2 {
		t.Fatalf("Enable = %+v, %v (extra permissions must be dropped)", info, err)
	}
	b, err := m.Load("hello")
	if err != nil || b.Script != `fx.ui.notify("hi")` {
		t.Fatalf("Load = %+v, %v", b, err)
	}

	// Storage round trip; a plugin without the permission is refused.
	if err := m.StorageSet("hello", "k", json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	got, err := m.StorageGet("hello")
	if err != nil || string(got["k"]) != `{"a":1}` {
		t.Fatalf("StorageGet = %v, %v", got, err)
	}
	if err := m.StorageSet("bad", "k", json.RawMessage(`1`)); err == nil {
		t.Fatal("storage allowed for a plugin without permission")
	}
	if err := m.CheckSave("hello"); err == nil {
		t.Fatal("files.save allowed without permission")
	}

	m.Disable("hello")
	if _, err := m.Load("hello"); err == nil {
		t.Fatal("loaded after disable")
	}
	m.Stop()
	if _, err := m.StorageGet("hello"); err == nil {
		t.Fatal("storage works with the module off")
	}
}

// An update that asks for a new permission keeps the plugin off until the
// user grants it.
func TestNewPermissionNeedsConsent(t *testing.T) {
	fs1 := fstest.MapFS{"p/plugin.json": {Data: []byte(`{"id":"p","permissions":["storage"]}`)}, "p/main.js": {}}
	m := newModule(t, fs1, nil)
	if _, err := m.Enable("p", []string{"storage"}); err != nil {
		t.Fatal(err)
	}
	m.bundled = fstest.MapFS{"p/plugin.json": {Data: []byte(`{"id":"p","permissions":["storage","terminal.read"]}`)}, "p/main.js": {}}
	p := m.List()[0]
	if p.Enabled || len(p.Missing) != 1 || p.Missing[0] != "terminal.read" {
		t.Fatalf("after update = %+v", p)
	}
}

func mustWrite(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
