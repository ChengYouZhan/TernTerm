package clipath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeEnv struct {
	path   string
	canSet bool
	sets   int
}

func (f *fakeEnv) Get() (string, error) { return f.path, nil }
func (f *fakeEnv) Set(v string) error   { f.path = v; f.sets++; return nil }
func (f *fakeEnv) CanSet() bool         { return f.canSet }

func newTestManager(t *testing.T, env *fakeEnv) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	app := filepath.Join(root, "Downloads", "Ternterm")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(app, "ternterm-cli.exe"), "cli-v1")
	return &Manager{binDir: filepath.Join(root, "bin"), appDir: app, cliName: "ternterm-cli.exe", env: env, goos: "windows"}, root
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
		t.Fatal(err)
	}
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

// Moving the unzipped app folder must not break the command: PATH points at
// the fixed bin folder, and Sync refreshes the copy from wherever the app now
// runs.
func TestPathSurvivesMovingTheAppFolder(t *testing.T) {
	env := &fakeEnv{path: `C:\Windows;C:\Tools`, canSet: true}
	m, root := newTestManager(t, env)

	st, err := m.Enable()
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || !st.OnPath || read(m.target()) != "cli-v1" {
		t.Fatalf("after Enable: %+v, copy=%q", st, read(m.target()))
	}
	if env.path != `C:\Windows;C:\Tools;`+m.binDir {
		t.Fatalf("PATH = %q", env.path)
	}

	// The user moves the folder somewhere else and a newer CLI ships there.
	moved := filepath.Join(root, "Apps", "Ternterm")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(m.appDir, moved); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(moved, "ternterm-cli.exe"), "cli-v2")
	m.appDir = moved

	if err := m.Sync(); err != nil {
		t.Fatal(err)
	}
	if read(m.target()) != "cli-v2" {
		t.Fatalf("copy after Sync = %q", read(m.target()))
	}
	if env.sets != 1 || !m.Status().OnPath {
		t.Fatalf("PATH should be unchanged by Sync: sets=%d path=%q", env.sets, env.path)
	}
}

func TestEnableIsIdempotentAndDisableRemovesOnlyOurEntry(t *testing.T) {
	env := &fakeEnv{path: `C:\Windows;C:\Tools`, canSet: true}
	m, _ := newTestManager(t, env)
	if _, err := m.Enable(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Enable(); err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.ToLower(env.path), strings.ToLower(m.binDir)) != 1 {
		t.Fatalf("PATH has duplicates: %q", env.path)
	}
	write(t, filepath.Join(m.binDir, "keep.txt"), "user file")
	st, err := m.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if env.path != `C:\Windows;C:\Tools` || st.Installed || st.OnPath {
		t.Fatalf("after Disable: %+v path=%q", st, env.path)
	}
	if read(filepath.Join(m.binDir, "keep.txt")) != "user file" {
		t.Fatal("Disable touched another file in the bin folder")
	}
}

func TestSyncDoesNothingUntilEnabled(t *testing.T) {
	m, _ := newTestManager(t, &fakeEnv{canSet: true})
	if err := m.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.binDir); !os.IsNotExist(err) {
		t.Fatal("Sync created the bin folder without the user enabling it")
	}
}

func TestEnableWithoutCLINextToApp(t *testing.T) {
	m, _ := newTestManager(t, &fakeEnv{canSet: true})
	os.Remove(m.source())
	if _, err := m.Enable(); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestStatusWhereTernTermCannotEditPath(t *testing.T) {
	env := &fakeEnv{path: "/usr/bin", canSet: false}
	m, _ := newTestManager(t, env)
	m.goos = "linux"
	st, err := m.Enable()
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || st.OnPath || st.CanEditPath || !strings.Contains(st.PathHint, m.binDir) || env.sets != 0 {
		t.Fatalf("status = %+v sets=%d", st, env.sets)
	}
}

func TestStatusDetectsInstallerAppDirOnPath(t *testing.T) {
	env := &fakeEnv{canSet: true}
	m, _ := newTestManager(t, env)
	env.path = `C:\Windows;` + strings.ToUpper(m.appDir) + `\`
	if st := m.Status(); !st.AppDirOnPath || st.OnPath {
		t.Fatalf("status = %+v", st)
	}
}

func TestPathListHelpersOnWindows(t *testing.T) {
	t.Setenv("TT_TEST_HOME", `C:\Users\me`)
	list := `%TT_TEST_HOME%\bin;C:\Tools\;;C:\Other`
	if !containsEntry(list, `c:\users\ME\bin\`, "windows") {
		t.Fatal("expanded %VAR% entry not matched")
	}
	if !containsEntry(list, `C:/Tools`, "windows") {
		t.Fatal("slash/trailing separator variant not matched")
	}
	if got := removeEntry(list, `C:\tools`, "windows"); got != `%TT_TEST_HOME%\bin;C:\Other` {
		t.Fatalf("removeEntry = %q", got)
	}
	if got := addEntry(`C:\A;`, `C:\B`, "windows"); got != `C:\A;C:\B` {
		t.Fatalf("addEntry = %q", got)
	}
	if got := addEntry("", `C:\B`, "windows"); got != `C:\B` {
		t.Fatalf("addEntry empty = %q", got)
	}
}

func TestEditPathForInstaller(t *testing.T) {
	env := &fakeEnv{path: `C:\Windows`, canSet: true}
	dir := `C:\Users\me\AppData\Local\Programs\Ternterm`
	for i := 0; i < 2; i++ {
		if err := editPath(env, true, dir, "windows"); err != nil {
			t.Fatal(err)
		}
	}
	if env.path != `C:\Windows;`+dir || env.sets != 1 {
		t.Fatalf("after add: %q sets=%d", env.path, env.sets)
	}
	if err := editPath(env, false, dir+`\`, "windows"); err != nil {
		t.Fatal(err)
	}
	if env.path != `C:\Windows` {
		t.Fatalf("after remove: %q", env.path)
	}
}

func TestRunInstallerCommandIgnoresOtherArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"--mcp-stdio"}, {"--path-add"}, {"exec", "local"}} {
		if handled, _ := RunInstallerCommand(args); handled {
			t.Fatalf("handled %v", args)
		}
	}
}
