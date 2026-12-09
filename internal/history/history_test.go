package history

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ternterm/internal/events"
)

type recorder struct{ machines []string }

func (r *recorder) Emit(name string, data ...any) {
	if name == EventChanged {
		r.machines = append(r.machines, data[0].(string))
	}
}

// newStarted returns a running module whose clock advances 1s per call.
func newStarted(t *testing.T, path string) (*Module, *recorder) {
	t.Helper()
	rec := &recorder{}
	m := New(path, rec)
	clock := time.Unix(1_000_000, 0)
	m.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return m, rec
}

func cmds(t *testing.T, m *Module, machine string) []string {
	t.Helper()
	list, err := m.List(machine)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		s := e.Cmd
		if e.Fav != 0 {
			s = fmt.Sprintf("%d:%s", e.Fav, s)
		}
		out = append(out, s)
	}
	return out
}

func eq(t *testing.T, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAddDedupesAndOrdersByRecent(t *testing.T) {
	m, rec := newStarted(t, filepath.Join(t.TempDir(), "history.json"))
	for _, c := range []string{"ls", "cd /tmp", "ls  ", "make"} {
		m.Add("dev@box:22", c)
	}
	eq(t, cmds(t, m, "dev@box:22"), "make", "ls", "cd /tmp")
	list, _ := m.List("dev@box:22")
	if list[1].Count != 2 {
		t.Errorf("ls count = %d, want 2", list[1].Count)
	}
	eq(t, cmds(t, m, "other"))
	if len(rec.machines) != 4 || rec.machines[0] != "dev@box:22" {
		t.Errorf("events = %v", rec.machines)
	}
}

func TestAddIgnoresSpacePrefixedAndJunk(t *testing.T) {
	m, _ := newStarted(t, filepath.Join(t.TempDir(), "history.json"))
	m.Add("local", " mysql -pSECRET")
	m.Add("local", "   ")
	m.Add("local", "a\nb")
	m.Add("", "ls")
	eq(t, cmds(t, m, "local"))
}

func TestFavoritesOrderMoveAndRemove(t *testing.T) {
	m, _ := newStarted(t, filepath.Join(t.TempDir(), "history.json"))
	for _, c := range []string{"a", "b", "c", "d"} {
		m.Add("x", c)
	}
	m.SetFavorite("x", "c", true)
	m.SetFavorite("x", "a", true)
	m.SetFavorite("x", "never run", true)
	eq(t, cmds(t, m, "x"), "1:c", "2:a", "3:never run", "d", "b")

	m.MoveFavorite("x", "never run", 1)
	eq(t, cmds(t, m, "x"), "1:never run", "2:c", "3:a", "d", "b")

	m.SetFavorite("x", "c", false)
	eq(t, cmds(t, m, "x"), "1:never run", "2:a", "d", "c", "b")

	m.Delete("x", "never run")
	eq(t, cmds(t, m, "x"), "1:a", "d", "c", "b")

	if err := m.MoveFavorite("x", "d", 1); err == nil {
		t.Error("moving a non-favorite should fail")
	}
}

func TestClearKeepsFavorites(t *testing.T) {
	m, _ := newStarted(t, filepath.Join(t.TempDir(), "history.json"))
	m.Add("x", "a")
	m.Add("x", "b")
	m.SetFavorite("x", "a", true)
	m.Clear("x")
	eq(t, cmds(t, m, "x"), "1:a")
}

func TestPruneKeepsFavoritesAndRecent(t *testing.T) {
	m, _ := newStarted(t, filepath.Join(t.TempDir(), "history.json"))
	m.Add("x", "old favorite")
	m.SetFavorite("x", "old favorite", true)
	for i := 0; i < maxPerMachine+10; i++ {
		m.Add("x", fmt.Sprintf("cmd %d", i))
	}
	list, _ := m.List("x")
	if len(list) != maxPerMachine+1 {
		t.Fatalf("kept %d entries, want %d", len(list), maxPerMachine+1)
	}
	if list[0].Cmd != "old favorite" || list[1].Cmd != fmt.Sprintf("cmd %d", maxPerMachine+9) {
		t.Errorf("first entries %q, %q", list[0].Cmd, list[1].Cmd)
	}
	if list[len(list)-1].Cmd != "cmd 10" {
		t.Errorf("oldest kept = %q, want cmd 10", list[len(list)-1].Cmd)
	}
}

func TestPersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	m, _ := newStarted(t, path)
	m.Add("x", "ls")
	m.SetFavorite("x", "ls", true)
	m.Stop()

	m2, _ := newStarted(t, path)
	eq(t, cmds(t, m2, "x"), "1:ls")
}

func TestDisabledRecordsNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	m, _ := newStarted(t, path)
	m.Stop()
	if err := m.Add("x", "ls"); err != nil {
		t.Errorf("Add while disabled = %v, want a silent no-op", err)
	}
	if _, err := m.List("x"); err == nil {
		t.Error("List while disabled should fail")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a disabled module wrote the history file")
	}
}

func TestDamagedFileIsKeptAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	os.WriteFile(path, []byte("{not json"), 0o600)
	m := New(path, events.Nop{})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ".bad"); err != nil || string(b) != "{not json" {
		t.Errorf("damaged file not kept: %v", err)
	}
	m.Add("x", "ls")
	eq(t, cmds(t, m, "x"), "ls")
}
