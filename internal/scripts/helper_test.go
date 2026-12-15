package scripts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"ternterm/internal/terminal"
)

// highlight() must name the line the script just read or matched; the UI
// would otherwise mark wherever the cursor has moved to by then.
func TestHelperHighlightSendsMatchedLine(t *testing.T) {
	py := findPython()
	if py == "" {
		t.Skip("python not installed")
	}
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream":
			io.WriteString(w, `{"type":"line","text":"INFO ok"}`+"\n"+`{"type":"line","text":"ERROR boom"}`+"\n"+`{"type":"stopping"}`+"\n")
		case "/expect":
			io.WriteString(w, `{"matched":"login:","line":"host login:"}`)
		case "/highlight":
			var b struct{ Line string }
			json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			got = append(got, b.Line)
			mu.Unlock()
			io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ternterm.py"), []byte(terntermPySource), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "s.py")
	os.WriteFile(script, []byte(`import ternterm as tt
for line in tt.lines():
    if "ERROR" in line:
        tt.highlight("#f00")
tt.expect("login:")
tt.highlight()
tt.highlight("#0f0", "given")
`), 0o644)
	cmd := exec.Command(py, script)
	cmd.Env = append(os.Environ(), "TERNTERM_API="+srv.URL, "TERNTERM_TOKEN=x", "NO_PROXY=127.0.0.1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if want := []string{"ERROR boom", "host login:", "given"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("highlighted lines = %q, want %q", got, want)
	}
}

// An outdated ternterm.py is replaced on start, keeping the old file once.
func TestStartUpdatesOutdatedHelper(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "ternterm.py")
	if err := os.WriteFile(helper, []byte("# old"), 0o644); err != nil {
		t.Fatal(err)
	}
	emit := &captureEmit{}
	mod := New(dir, terminal.NewManager(emit), emit)
	if err := mod.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer mod.Stop()
	if b, _ := os.ReadFile(helper); string(b) != terntermPySource {
		t.Fatal("outdated helper was not updated")
	}
	if b, _ := os.ReadFile(helper + ".bak"); string(b) != "# old" {
		t.Fatalf("old helper not kept, got %q", b)
	}
	if list, _ := mod.List(); len(list) != 0 {
		t.Fatalf("helper files listed as user scripts: %+v", list)
	}
}
