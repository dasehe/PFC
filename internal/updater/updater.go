// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DefaultRepo = "dasehe/PFC"

// downloadPrefix is the only place binaries may be installed from.
var downloadPrefix = "https://github.com/" + DefaultRepo + "/releases/download/"

type ReleaseInfo struct {
	TagName    string `json:"tag_name"`
	Prerelease bool   `json:"prerelease"`
	HTMLURL    string `json:"html_url"`
	AssetURL   string `json:"asset_url"`
	AssetName  string `json:"asset_name,omitempty"`
}

type ghRelease struct {
	TagName    string `json:"tag_name"`
	Prerelease bool   `json:"prerelease"`
	Draft      bool   `json:"draft"`
	HTMLURL    string `json:"html_url"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// AssetName returns the release asset filename for a binary ("pfc-server" or "pfc-agent").
func AssetName(binary, goos, goarch string) string {
	name := fmt.Sprintf("%s-%s-%s", binary, goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// Check queries GitHub Releases for the latest pfc-server release matching channel ("dev" or "stable").
func Check(repo, channel string) (*ReleaseInfo, error) {
	return CheckAsset(repo, channel, AssetName("pfc-server", runtime.GOOS, runtime.GOARCH))
}

// CheckAsset queries GitHub Releases for a specific asset matching channel ("dev" or "stable").
// Uses api.github.com with a 60s cache and falls back to github.com/releases.atom / /releases/latest
// so it never breaks under GitHub API 403 rate limits.
func CheckAsset(repo, channel, wantAsset string) (*ReleaseInfo, error) {
	if repo == "" {
		repo = DefaultRepo
	}
	if rel, ok := getCachedRelease(repo, channel, wantAsset); ok {
		return rel, nil
	}

	if rel, err := checkViaAPI(repo, channel, wantAsset); err == nil {
		setCachedRelease(repo, channel, wantAsset, rel)
		return rel, nil
	}

	rel, err := checkViaWeb(repo, channel, wantAsset)
	if err != nil {
		return nil, err
	}
	setCachedRelease(repo, channel, wantAsset, rel)
	return rel, nil
}

var (
	cacheMu    sync.Mutex
	cacheStore = map[string]cachedRel{}
)

type cachedRel struct {
	rel *ReleaseInfo
	exp time.Time
}

func getCachedRelease(repo, channel, asset string) (*ReleaseInfo, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	c, ok := cacheStore[repo+"|"+channel+"|"+asset]
	if !ok || time.Now().After(c.exp) {
		return nil, false
	}
	cp := *c.rel
	return &cp, true
}

func setCachedRelease(repo, channel, asset string, rel *ReleaseInfo) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cp := *rel
	cacheStore[repo+"|"+channel+"|"+asset] = cachedRel{rel: &cp, exp: time.Now().Add(60 * time.Second)}
}

func checkViaAPI(repo, channel, wantAsset string) (*ReleaseInfo, error) {
	client := &http.Client{Timeout: 8 * time.Second}
	url := fmt.Sprintf("https://api.github.com/repos/%s/releases", repo)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "pfc-updater")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github api returned %s", resp.Status)
	}

	var releases []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, err
	}

	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		if channel != "dev" && rel.Prerelease {
			continue
		}
		for _, a := range rel.Assets {
			if a.Name == wantAsset {
				return &ReleaseInfo{
					TagName:    rel.TagName,
					Prerelease: rel.Prerelease,
					HTMLURL:    rel.HTMLURL,
					AssetURL:   a.BrowserDownloadURL,
					AssetName:  a.Name,
				}, nil
			}
		}
	}
	return nil, fmt.Errorf("no %s release found with asset %s", channel, wantAsset)
}

func checkViaWeb(repo, channel, wantAsset string) (*ReleaseInfo, error) {
	if channel != "dev" {
		// /releases/latest redirects to /releases/tag/<tag> for latest non-prerelease
		client := &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := client.Get(fmt.Sprintf("https://github.com/%s/releases/latest", repo))
		if err != nil {
			return nil, err
		}
		_ = resp.Body.Close()
		loc := resp.Header.Get("Location")
		const marker = "/releases/tag/"
		if idx := strings.Index(loc, marker); idx >= 0 {
			tag := loc[idx+len(marker):]
			return &ReleaseInfo{
				TagName:    tag,
				Prerelease: false,
				HTMLURL:    fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, tag),
				AssetURL:   fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, wantAsset),
				AssetName:  wantAsset,
			}, nil
		}
		return nil, fmt.Errorf("no stable release found")
	}

	// Dev channel: parse releases.atom (rate-limit free) with cache-busting query param
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(fmt.Sprintf("https://github.com/%s/releases.atom?t=%d", repo, time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("releases.atom returned %s", resp.Status)
	}
	var feed struct {
		Entries []struct {
			ID string `xml:"id"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return nil, err
	}
	for _, e := range feed.Entries {
		parts := strings.Split(e.ID, "/")
		tag := parts[len(parts)-1]
		if tag != "" {
			return &ReleaseInfo{
				TagName:    tag,
				Prerelease: strings.Contains(tag, "-"),
				HTMLURL:    fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, tag),
				AssetURL:   fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, wantAsset),
				AssetName:  wantAsset,
			}, nil
		}
	}
	return nil, fmt.Errorf("no dev releases found in feed")
}

// CompareVersions compares two semver-like tags (e.g. "v0.9.2-dev" vs "v0.9.2").
// Returns -1 if a < b, 0 if equal, 1 if a > b.
func CompareVersions(a, b string) int {
	am, an, ap, apre := parseVer(a)
	bm, bn, bp, bpre := parseVer(b)
	switch {
	case am != bm:
		return cmpInt(am, bm)
	case an != bn:
		return cmpInt(an, bn)
	case ap != bp:
		return cmpInt(ap, bp)
	case apre == bpre:
		return 0
	case apre == "":
		return 1 // stable > prerelease of same version
	case bpre == "":
		return -1
	default:
		if apre < bpre {
			return -1
		}
		return 1
	}
}

// IsMinorOrMajorDiff returns true when two version tags differ in major or minor number.
func IsMinorOrMajorDiff(a, b string) bool {
	am, an, _, _ := parseVer(a)
	bm, bn, _, _ := parseVer(b)
	return am != bm || an != bn
}

func parseVer(v string) (major, minor, patch int, pre string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.Index(v, "-"); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) > 0 {
		major, _ = strconv.Atoi(parts[0])
	}
	if len(parts) > 1 {
		minor, _ = strconv.Atoi(parts[1])
	}
	if len(parts) > 2 {
		patch, _ = strconv.Atoi(parts[2])
	}
	return
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	return 1
}

// CleanupOld removes any leftover .old executable from a prior Windows self-update.
func CleanupOld() {
	if exePath, err := os.Executable(); err == nil {
		_ = os.Remove(exePath + ".old")
	}
}

// Apply downloads the release asset and atomically replaces the running executable.
func Apply(rel *ReleaseInfo) error {
	if rel == nil || rel.AssetURL == "" {
		return fmt.Errorf("missing release asset URL")
	}
	// The URL may come from a server over plain HTTP: trust only our releases.
	sumsURL, asset, err := checksumsURL(rel.AssetURL)
	if err != nil {
		return err
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 60 * time.Second}
	want, err := fetchChecksum(client, sumsURL, asset)
	if err != nil {
		return fmt.Errorf("checksum: %w", err)
	}
	resp, err := client.Get(rel.AssetURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned %s", resp.Status)
	}

	tmpPath := exePath + ".new"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(f, io.TeeReader(resp.Body, sum))
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if n < 1024*100 {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("downloaded binary unexpectedly small (%d bytes)", n)
	}

	if got := hex.EncodeToString(sum.Sum(nil)); got != want {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("checksum mismatch for %s", asset)
	}

	hdr := make([]byte, 4)
	if rf, err := os.Open(tmpPath); err == nil {
		_, _ = rf.Read(hdr)
		_ = rf.Close()
	}

	if runtime.GOOS == "linux" {
		if !strings.HasPrefix(string(hdr), "\x7fELF") {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("downloaded file is not a valid ELF binary")
		}
		// Keep a .bak copy of the previous binary for quick rollback.
		if cur, err := os.ReadFile(exePath); err == nil {
			_ = os.WriteFile(exePath+".bak", cur, 0o755)
		}
		return os.Rename(tmpPath, exePath)
	}

	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(string(hdr), "MZ") {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("downloaded file is not a valid PE executable")
		}
		oldPath := exePath + ".old"
		_ = os.Remove(oldPath)
		if err := os.Rename(exePath, oldPath); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("rename running exe: %w", err)
		}
		if err := os.Rename(tmpPath, exePath); err != nil {
			_ = os.Rename(oldPath, exePath)
			return fmt.Errorf("promote new exe: %w", err)
		}
		return nil
	}

	return os.Rename(tmpPath, exePath)
}

// checksumsURL validates an asset URL and returns its release's checksum file.
func checksumsURL(assetURL string) (sums, asset string, err error) {
	bad := fmt.Errorf("refusing to download from %q: not a %s release", assetURL, DefaultRepo)
	if len(assetURL) <= len(downloadPrefix) || !strings.EqualFold(assetURL[:len(downloadPrefix)], downloadPrefix) {
		return "", "", bad
	}
	tag, name, ok := strings.Cut(assetURL[len(downloadPrefix):], "/")
	if !ok || !safeSegment(tag) || !safeSegment(name) {
		return "", "", bad
	}
	return assetURL[:len(assetURL)-len(name)] + "checksums.txt", name, nil
}

func safeSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\?#%`)
}

func fetchChecksum(client *http.Client, url, asset string) (string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksums.txt returned %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%s not listed in checksums.txt", asset)
}
