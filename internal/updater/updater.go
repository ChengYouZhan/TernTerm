// Package updater checks GitHub Releases for newer Ternterm versions and can
// download, verify (SHA256), extract, swap the binary, and relaunch on demand.
package updater

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"ternterm/internal/events"
	"ternterm/internal/version"
)

const (
	DefaultRepo   = "ChengYouZhan/TernTerm"
	EventProgress = "updater:progress"
)

type CheckResult struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	ReleaseURL     string `json:"releaseUrl"`
	ReleaseNotes   string `json:"releaseNotes"`
	PublishedAt    string `json:"publishedAt"`
	AssetName      string `json:"assetName,omitempty"`
	AssetURL       string `json:"assetUrl,omitempty"`
	AssetSize      int64  `json:"assetSize,omitempty"`
	SHA256URL      string `json:"sha256Url,omitempty"`
	CanAutoApply   bool   `json:"canAutoApply"`
}

type Progress struct {
	Stage   string `json:"stage"` // downloading | verifying | extracting | applying | restarting | error
	Bytes   int64  `json:"bytes"`
	Total   int64  `json:"total"`
	Message string `json:"message,omitempty"`
}

type Updater struct {
	repo       string
	apiBase    string
	webBase    string
	client     *http.Client
	emit       events.Emitter
	curVersion func() string
	goos       string
	goarch     string

	mu       sync.Mutex
	applying bool
}

func New(emit events.Emitter) *Updater {
	return &Updater{
		repo:       DefaultRepo,
		apiBase:    "https://api.github.com",
		webBase:    "https://github.com",
		client:     &http.Client{Timeout: 0}, // per-request context controls timeout
		emit:       emit,
		curVersion: func() string { return version.Current().Version },
		goos:       runtime.GOOS,
		goarch:     runtime.GOARCH,
	}
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	PublishedAt string    `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func (u *Updater) userAgent() string {
	return "Ternterm/" + strings.TrimPrefix(u.curVersion(), "v")
}

// Check queries GitHub Releases for the latest published release.
func (u *Updater) Check(ctx context.Context) (CheckResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	url := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(u.apiBase, "/"), u.repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return CheckResult{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", u.userAgent())

	resp, err := u.client.Do(req)
	if err != nil {
		return CheckResult{}, fmt.Errorf("check update: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return CheckResult{}, errors.New("no published releases found on GitHub")
	}
	// Unauthenticated GitHub API requests share a 60 req/hr limit per public IP.
	// Fall back to the web releases/latest redirect (which has no API rate limit).
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return u.checkViaWebRedirect(ctx)
	}
	if resp.StatusCode != http.StatusOK {
		return CheckResult{}, fmt.Errorf("GitHub API returned %s", resp.Status)
	}

	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return CheckResult{}, fmt.Errorf("decode release: %w", err)
	}

	cur := strings.TrimPrefix(strings.TrimSpace(u.curVersion()), "v")
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	res := CheckResult{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      CompareVersions(latest, cur) > 0,
		ReleaseURL:     rel.HTMLURL,
		ReleaseNotes:   strings.TrimSpace(rel.Body),
		PublishedAt:    rel.PublishedAt,
	}

	if asset, shaURL := matchAsset(rel.Assets, latest, u.goos, u.goarch); asset != nil {
		res.AssetName = asset.Name
		res.AssetURL = asset.BrowserDownloadURL
		res.AssetSize = asset.Size
		res.SHA256URL = shaURL
		res.CanAutoApply = u.goos == "windows" || u.goos == "linux"
	}
	return res, nil
}

// checkViaWebRedirect resolves the latest release tag by following GitHub's
// /releases/latest redirect (no API rate limit), then probes the platform asset.
func (u *Updater) checkViaWebRedirect(ctx context.Context) (CheckResult, error) {
	webBase := u.webBase
	if webBase == "" {
		webBase = "https://github.com"
	}
	latestURL := fmt.Sprintf("%s/%s/releases/latest", strings.TrimRight(webBase, "/"), u.repo)

	noRedirect := *u.client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return CheckResult{}, err
	}
	req.Header.Set("User-Agent", u.userAgent())

	resp, err := noRedirect.Do(req)
	if err != nil {
		return CheckResult{}, fmt.Errorf("check update (web fallback): %w", err)
	}
	resp.Body.Close()

	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return CheckResult{}, fmt.Errorf("GitHub Releases returned %s", resp.Status)
	}
	loc := resp.Header.Get("Location")
	idx := strings.LastIndex(loc, "/releases/tag/")
	if idx < 0 {
		return CheckResult{}, errors.New("no published releases found on GitHub")
	}
	tag := strings.TrimSpace(loc[idx+len("/releases/tag/"):])
	if tag == "" {
		return CheckResult{}, errors.New("no published releases found on GitHub")
	}

	cur := strings.TrimPrefix(strings.TrimSpace(u.curVersion()), "v")
	latest := strings.TrimPrefix(tag, "v")
	releaseURL := loc
	if !strings.HasPrefix(releaseURL, "http") {
		releaseURL = strings.TrimRight(webBase, "/") + loc
	}
	res := CheckResult{
		CurrentVersion: cur,
		LatestVersion:  latest,
		HasUpdate:      CompareVersions(latest, cur) > 0,
		ReleaseURL:     releaseURL,
	}

	if name := expectedAssetName(latest, u.goos, u.goarch); name != "" {
		dlBase := fmt.Sprintf("%s/%s/releases/download/%s", strings.TrimRight(webBase, "/"), u.repo, tag)
		assetURL := dlBase + "/" + name
		if size, ok := u.probeAsset(ctx, assetURL); ok {
			res.AssetName = name
			res.AssetURL = assetURL
			res.AssetSize = size
			res.CanAutoApply = u.goos == "windows" || u.goos == "linux"
			shaURL := assetURL + ".sha256"
			if _, ok := u.probeAsset(ctx, shaURL); ok {
				res.SHA256URL = shaURL
			}
		}
	}
	return res, nil
}

// probeAsset verifies a release asset URL exists and returns its byte size.
// Uses GET with Range: bytes=0-0 instead of HEAD because GitHub's CDN redirects
// to GET-presigned storage URLs that reject HEAD requests.
func (u *Updater) probeAsset(ctx context.Context, url string) (int64, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("User-Agent", u.userAgent())
	req.Header.Set("Range", "bytes=0-0")
	resp, err := u.client.Do(req)
	if err != nil {
		return 0, false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, false
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndexByte(cr, '/'); i >= 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil && n > 0 {
				return n, true
			}
		}
	}
	if resp.ContentLength > 0 {
		return resp.ContentLength, true
	}
	return 0, true
}

func expectedAssetName(ver, goos, goarch string) string {
	switch goos {
	case "windows":
		return fmt.Sprintf("Ternterm-%s-windows-%s.zip", ver, goarch)
	case "linux":
		return fmt.Sprintf("Ternterm-%s-linux-%s.tar.gz", ver, goarch)
	case "darwin":
		return fmt.Sprintf("Ternterm-%s-macos-universal.zip", ver)
	default:
		return ""
	}
}

// Apply downloads the release archive, verifies its SHA256 checksum (when a
// .sha256 sidecar is provided), extracts the binary, replaces the current
// executable, and launches the updated binary. The caller should quit the app
// once Apply returns nil.
func (u *Updater) Apply(ctx context.Context, res CheckResult) error {
	if !res.CanAutoApply || res.AssetURL == "" {
		return errors.New("automatic update is not available for this platform")
	}
	u.mu.Lock()
	if u.applying {
		u.mu.Unlock()
		return errors.New("an update is already in progress")
	}
	u.applying = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.applying = false
		u.mu.Unlock()
	}()

	tmpDir, err := os.MkdirTemp("", "ternterm-update-*")
	if err != nil {
		return err
	}
	// Clean up temp files on failure; on success the relaunched process does not need them.
	defer os.RemoveAll(tmpDir)

	archiveName := res.AssetName
	if archiveName == "" {
		archiveName = path.Base(res.AssetURL)
	}
	archivePath := filepath.Join(tmpDir, archiveName)

	// 1. Download archive
	u.progress(Progress{Stage: "downloading", Total: res.AssetSize})
	if err := u.downloadFile(ctx, res.AssetURL, archivePath, res.AssetSize); err != nil {
		u.progress(Progress{Stage: "error", Message: err.Error()})
		return err
	}

	// 2. Verify SHA256 if sidecar is available
	if res.SHA256URL != "" {
		u.progress(Progress{Stage: "verifying"})
		if err := u.verifySHA256(ctx, res.SHA256URL, archivePath); err != nil {
			u.progress(Progress{Stage: "error", Message: err.Error()})
			return err
		}
	}

	// 3. Extract the app and, when the archive has it (1.4.0+), the CLI.
	u.progress(Progress{Stage: "extracting"})
	guiName, cliName := binaryNames(u.goos)
	extractedGUI, err := extractBinary(archivePath, tmpDir, guiName)
	if err != nil {
		u.progress(Progress{Stage: "error", Message: err.Error()})
		return err
	}
	curExe, err := os.Executable()
	if err != nil {
		u.progress(Progress{Stage: "error", Message: err.Error()})
		return fmt.Errorf("locate executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(curExe); err == nil {
		curExe = resolved
	}
	swaps := []swap{{src: extractedGUI, dst: curExe}}
	// The CLI always goes next to the app, even if it was not there before:
	// that is where the MCP server looks for it and tells agents about it.
	if extractedCLI, err := extractBinary(archivePath, tmpDir, cliName); err == nil {
		swaps = append(swaps, swap{src: extractedCLI, dst: filepath.Join(filepath.Dir(curExe), cliName)})
	}

	// 4. Swap binaries & relaunch
	u.progress(Progress{Stage: "applying"})
	if err := installFiles(swaps); err != nil {
		u.progress(Progress{Stage: "error", Message: err.Error()})
		return err
	}
	if err := relaunch(curExe); err != nil {
		u.progress(Progress{Stage: "error", Message: err.Error()})
		return fmt.Errorf("relaunch updated app: %w", err)
	}
	u.progress(Progress{Stage: "restarting"})
	return nil
}

// binaryNames returns the file names of the app and the console CLI on goos.
func binaryNames(goos string) (gui, cli string) {
	if goos == "windows" {
		return "ternterm.exe", "ternterm-cli.exe"
	}
	return "ternterm", "ternterm-cli"
}

func (u *Updater) progress(p Progress) {
	if u.emit != nil {
		u.emit.Emit(EventProgress, p)
	}
}

func (u *Updater) downloadFile(ctx context.Context, url, dst string, expectedSize int64) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", u.userAgent())

	resp, err := u.client.Do(req)
	if err != nil {
		return fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}

	total := expectedSize
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}

	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 32*1024)
	var written int64
	lastEmit := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			written += int64(n)
			if time.Since(lastEmit) >= 120*time.Millisecond {
				u.progress(Progress{Stage: "downloading", Bytes: written, Total: total})
				lastEmit = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	u.progress(Progress{Stage: "downloading", Bytes: written, Total: total})
	return f.Close()
}

func (u *Updater) verifySHA256(ctx context.Context, shaURL, archivePath string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shaURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", u.userAgent())
	resp, err := u.client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch sha256: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch sha256: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return errors.New("empty sha256 checksum file")
	}
	want := strings.ToLower(fields[0])

	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		return fmt.Errorf("checksum mismatch: got %s, want %s", got, want)
	}
	return nil
}

func extractBinary(archivePath, dstDir, wantName string) (string, error) {
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(archivePath, dstDir, wantName)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(archivePath, dstDir, wantName)
	default:
		return "", fmt.Errorf("unsupported archive format: %s", filepath.Base(archivePath))
	}
}

func extractFromZip(zipPath, dstDir, wantName string) (string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer r.Close()

	wantLower := strings.ToLower(wantName)
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		if strings.ToLower(base) != wantLower {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		outPath := filepath.Join(dstDir, wantName)
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
		return outPath, nil
	}
	return "", fmt.Errorf("%s not found in %s", wantName, filepath.Base(zipPath))
}

func extractFromTarGz(tgzPath, dstDir, wantName string) (string, error) {
	f, err := os.Open(tgzPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	wantLower := strings.ToLower(wantName)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(strings.ReplaceAll(hdr.Name, "\\", "/"))
		if strings.ToLower(base) != wantLower {
			continue
		}
		outPath := filepath.Join(dstDir, wantName)
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
		return outPath, nil
	}
	return "", fmt.Errorf("%s not found in %s", wantName, filepath.Base(tgzPath))
}

// matchAsset finds the versioned archive for this platform by its exact name,
// so versionless copies uploaded for "latest" download links (for example
// Ternterm-windows-amd64-portable.zip) are never picked.
func matchAsset(assets []ghAsset, ver, goos, goarch string) (*ghAsset, string) {
	want := expectedAssetName(ver, goos, goarch)
	if want == "" {
		return nil, ""
	}
	var found *ghAsset
	for i := range assets {
		if strings.EqualFold(assets[i].Name, want) {
			found = &assets[i]
			break
		}
	}
	if found == nil {
		return nil, ""
	}
	shaName := strings.ToLower(found.Name + ".sha256")
	for _, a := range assets {
		if strings.ToLower(a.Name) == shaName {
			return found, a.BrowserDownloadURL
		}
	}
	return found, ""
}

// CompareVersions compares two semver strings (with optional leading "v").
// Returns 1 if a > b, -1 if a < b, 0 if equal.
func CompareVersions(a, b string) int {
	pa, preA := parseVer(a)
	pb, preB := parseVer(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	// Release beats pre-release (1.2.0 > 1.2.0-rc1).
	if preA == "" && preB != "" {
		return 1
	}
	if preA != "" && preB == "" {
		return -1
	}
	if preA != preB {
		if preA > preB {
			return 1
		}
		return -1
	}
	return 0
}

func parseVer(s string) ([3]int, string) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	var pre string
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
	}
	var out [3]int
	parts := strings.Split(s, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil {
			out[i] = n
		}
	}
	return out, pre
}

func copyFile(src, dst string, perm os.FileMode) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		os.Remove(dst)
		return err
	}
	return w.Close()
}
