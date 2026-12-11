package backup

import (
	"context"
	"path/filepath"
	"testing"

	"ternterm/internal/config"
	"ternterm/internal/history"
	"ternterm/internal/macro"
	"ternterm/internal/trigger"
)

type noopEmit struct{}

func (noopEmit) Emit(string, ...any) {}

func TestExportAndImportRoundTrip(t *testing.T) {
	dir1 := t.TempDir()
	st1, err := config.OpenPath(filepath.Join(dir1, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st1.SaveSSHProfile(config.SSHProfile{
		Name: "prod", Host: "10.0.0.1", Port: 22, User: "root", Auth: "password", HasPassword: true, Group: "Prod", Tags: []string{"api"},
	})
	_ = st1.SetUI(config.UIConfig{FontSize: 16, Theme: "light", Language: "zh-TW"})

	tr1 := trigger.New(filepath.Join(dir1, "triggers.json"), nil, noopEmit{})
	if _, err := tr1.Save(trigger.Rule{Name: "panic", Pattern: "Kernel panic", Enabled: true, Actions: []trigger.Action{{Type: "notify"}}}); err != nil {
		t.Fatal(err)
	}

	mac1 := macro.New(filepath.Join(dir1, "macros.json"), nil, noopEmit{})
	if _, err := mac1.Save(macro.Macro{Name: "status", Steps: []macro.Step{{Kind: "send", Text: "uptime", Enter: true}}}); err != nil {
		t.Fatal(err)
	}

	hist1 := history.New(filepath.Join(dir1, "history.json"), noopEmit{})
	_ = hist1.Start(context.Background())
	_ = hist1.Add("local", "git status")
	if err := hist1.SetFavorite("local", "git status", true); err != nil {
		t.Fatal(err)
	}

	svc1 := New(st1, tr1, mac1, hist1)
	bundle := svc1.Export()
	if len(bundle.SSHProfiles) != 1 || bundle.SSHProfiles[0].HasPassword {
		t.Fatalf("expected 1 SSH profile with HasPassword=false, got %+v", bundle.SSHProfiles)
	}

	outFile := filepath.Join(t.TempDir(), "backup.json")
	if err := svc1.ExportToFile(outFile); err != nil {
		t.Fatal(err)
	}

	// Import into a brand new clean directory.
	dir2 := t.TempDir()
	st2, _ := config.OpenPath(filepath.Join(dir2, "config.json"))
	tr2 := trigger.New(filepath.Join(dir2, "triggers.json"), nil, noopEmit{})
	mac2 := macro.New(filepath.Join(dir2, "macros.json"), nil, noopEmit{})
	hist2 := history.New(filepath.Join(dir2, "history.json"), noopEmit{})
	_ = hist2.Start(context.Background())

	svc2 := New(st2, tr2, mac2, hist2)
	sum, err := svc2.ImportFromFile(outFile, true)
	if err != nil {
		t.Fatal(err)
	}
	if sum.SSHCount != 1 || sum.TriggerCount != 1 || sum.MacroCount != 1 || sum.FavoriteCount != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if got := st2.SSHProfiles(); len(got) != 1 || got[0].Group != "Prod" || got[0].HasPassword {
		t.Fatalf("imported SSH = %+v", got)
	}
	if st2.UI().FontSize != 16 || st2.UI().Theme != "light" {
		t.Fatalf("imported UI = %+v", st2.UI())
	}
}
