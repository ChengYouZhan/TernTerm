package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.1.0", "1.1.0", 0},
		{"v1.2.0", "1.1.0", 1},
		{"1.1.0", "1.2.0", -1},
		{"1.10.0", "1.9.9", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.2.0", "1.2.0-rc1", 1},
		{"1.2.0-rc1", "1.2.0", -1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckAndVerifyZip(t *testing.T) {
	// Build a fake release zip containing ternterm.exe.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, err := zw.Create("ternterm.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("fake-new-binary")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipBytes := zipBuf.Bytes()
	sum := sha256.Sum256(zipBytes)
	sumLine := hex.EncodeToString(sum[:]) + "  Ternterm-1.2.0-windows-amd64.zip\n"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/repo/releases/latest":
			_ = json.NewEncoder(w).Encode(ghRelease{
				TagName:     "v1.2.0",
				HTMLURL:     "https://github.com/owner/repo/releases/tag/v1.2.0",
				Body:        "New features!",
				PublishedAt: "2026-12-11T00:00:00Z",
				Assets: []ghAsset{
					{Name: "Ternterm-1.2.0-windows-amd64.zip", Size: int64(len(zipBytes)), BrowserDownloadURL: srv.URL + "/dl/win.zip"},
					{Name: "Ternterm-1.2.0-windows-amd64.zip.sha256", Size: int64(len(sumLine)), BrowserDownloadURL: srv.URL + "/dl/win.zip.sha256"},
				},
			})
		case "/dl/win.zip":
			_, _ = w.Write(zipBytes)
		case "/dl/win.zip.sha256":
			_, _ = w.Write([]byte(sumLine))
		case "/dl/bad.sha256":
			_, _ = w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000  bad\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := &Updater{
		repo:       "owner/repo",
		apiBase:    srv.URL,
		client:     srv.Client(),
		curVersion: func() string { return "1.1.0" },
		goos:       "windows",
		goarch:     "amd64",
	}

	res, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasUpdate || res.LatestVersion != "1.2.0" || !res.CanAutoApply {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}

	tmp := t.TempDir()
	dst := filepath.Join(tmp, res.AssetName)
	if err := u.downloadFile(context.Background(), res.AssetURL, dst, res.AssetSize); err != nil {
		t.Fatal(err)
	}
	if err := u.verifySHA256(context.Background(), res.SHA256URL, dst); err != nil {
		t.Fatalf("valid sha256 failed: %v", err)
	}
	if err := u.verifySHA256(context.Background(), srv.URL+"/dl/bad.sha256", dst); err == nil {
		t.Fatal("expected checksum mismatch error")
	}

	bin, err := extractBinary(dst, tmp, "ternterm.exe")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(bin)
	if err != nil || string(got) != "fake-new-binary" {
		t.Fatalf("extracted binary = %q, err=%v", string(got), err)
	}
}

func TestExtractTarGz(t *testing.T) {
	tmp := t.TempDir()
	tgz := filepath.Join(tmp, "Ternterm-1.2.0-linux-amd64.tar.gz")
	f, err := os.Create(tgz)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	payload := []byte("linux-elf-binary")
	if err := tw.WriteHeader(&tar.Header{Name: "ternterm", Mode: 0o755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	bin, err := extractBinary(tgz, tmp, "ternterm")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(bin)
	if err != nil || string(got) != "linux-elf-binary" {
		t.Fatalf("extracted binary = %q, err=%v", string(got), err)
	}
}

func TestCheckFallbackOn403RateLimit(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/repo/releases/latest":
			http.Error(w, "API rate limit exceeded", http.StatusForbidden)
		case "/owner/repo/releases/latest":
			http.Redirect(w, r, srv.URL+"/owner/repo/releases/tag/v1.2.0", http.StatusFound)
		case "/owner/repo/releases/download/v1.2.0/Ternterm-1.2.0-windows-amd64.zip":
			w.Header().Set("Content-Range", "bytes 0-0/12345")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("P"))
		case "/owner/repo/releases/download/v1.2.0/Ternterm-1.2.0-windows-amd64.zip.sha256":
			w.Header().Set("Content-Range", "bytes 0-0/96")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("a"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := &Updater{
		repo:       "owner/repo",
		apiBase:    srv.URL,
		webBase:    srv.URL,
		client:     srv.Client(),
		curVersion: func() string { return "1.1.0" },
		goos:       "windows",
		goarch:     "amd64",
	}
	res, err := u.Check(context.Background())
	if err != nil {
		t.Fatalf("fallback Check failed: %v", err)
	}
	if !res.HasUpdate || res.LatestVersion != "1.2.0" || !res.CanAutoApply || res.AssetSize != 12345 || res.SHA256URL == "" {
		t.Fatalf("unexpected fallback CheckResult: %+v", res)
	}
}
