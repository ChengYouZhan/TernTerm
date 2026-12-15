package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The generated files are committed, so they must match their sources.
func TestSiteIsUpToDate(t *testing.T) {
	docs := filepath.Join("..", "..", "docs")
	files, err := generate(docs)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(docs, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
			t.Errorf("docs/%s is out of date: run go run ./cmd/gensite", name)
		}
	}
}
