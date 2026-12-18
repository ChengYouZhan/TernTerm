package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

// The update must replace the CLI too, and install it next to the app even
// when an older install had no CLI there.
func TestInstallFilesReplacesAppAndAddsCLI(t *testing.T) {
	src, app := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "ternterm.exe"), "new-gui")
	writeFile(t, filepath.Join(src, "ternterm-cli.exe"), "new-cli")
	writeFile(t, filepath.Join(app, "ternterm.exe"), "old-gui")

	err := installFiles([]swap{
		{src: filepath.Join(src, "ternterm.exe"), dst: filepath.Join(app, "ternterm.exe")},
		{src: filepath.Join(src, "ternterm-cli.exe"), dst: filepath.Join(app, "ternterm-cli.exe")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(app, "ternterm.exe")); got != "new-gui" {
		t.Fatalf("gui = %q", got)
	}
	if got := readFile(t, filepath.Join(app, "ternterm-cli.exe")); got != "new-cli" {
		t.Fatalf("cli = %q", got)
	}
	if got := readFile(t, filepath.Join(app, "ternterm.exe.old")); got != "old-gui" {
		t.Fatalf("backup = %q", got)
	}
}

// If the second file cannot be installed, the first is rolled back so the
// app and the CLI stay on the same version.
func TestInstallFilesRollsBackOnFailure(t *testing.T) {
	src, app := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "ternterm.exe"), "new-gui")
	writeFile(t, filepath.Join(app, "ternterm.exe"), "old-gui")
	writeFile(t, filepath.Join(app, "ternterm-cli.exe"), "old-cli")

	err := installFiles([]swap{
		{src: filepath.Join(src, "ternterm.exe"), dst: filepath.Join(app, "ternterm.exe")},
		{src: filepath.Join(src, "missing-cli.exe"), dst: filepath.Join(app, "ternterm-cli.exe")},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if got := readFile(t, filepath.Join(app, "ternterm.exe")); got != "old-gui" {
		t.Fatalf("gui after rollback = %q", got)
	}
	if got := readFile(t, filepath.Join(app, "ternterm-cli.exe")); got != "old-cli" {
		t.Fatalf("cli after rollback = %q", got)
	}
}

func TestCleanupOldIn(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"ternterm.exe.old", "ternterm-cli.exe.old", "ternterm-cli.old", "ternterm.exe"} {
		writeFile(t, filepath.Join(dir, n), "x")
	}
	cleanupOldIn(dir)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "ternterm.exe" {
		t.Fatalf("left: %v", entries)
	}
}

// Versionless copies for "latest" download links must never be picked.
func TestMatchAssetIgnoresVersionlessCopies(t *testing.T) {
	assets := []ghAsset{
		{Name: "Ternterm-Setup-x64.exe"},
		{Name: "Ternterm-windows-amd64-portable.zip"},
		{Name: "Ternterm-x-windows-amd64.zip"},
		{Name: "Ternterm-1.5.0-windows-amd64.zip", BrowserDownloadURL: "u"},
		{Name: "Ternterm-1.5.0-windows-amd64.zip.sha256", BrowserDownloadURL: "s"},
	}
	a, sha := matchAsset(assets, "1.5.0", "windows", "amd64")
	if a == nil || a.Name != "Ternterm-1.5.0-windows-amd64.zip" || sha != "s" {
		t.Fatalf("got %+v %q", a, sha)
	}
}
