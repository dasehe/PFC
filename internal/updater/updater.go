// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const DefaultRepo = "dasehe/PFC"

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
func CheckAsset(repo, channel, wantAsset string) (*ReleaseInfo, error) {
	if repo == "" {
		repo = DefaultRepo
	}
	client := &http.Client{Timeout: 10 * time.Second}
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
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 60 * time.Second}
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
	n, err := io.Copy(f, resp.Body)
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

// RestartSelf triggers a background restart on Windows via Scheduled Task (or exits for systemd on Linux).
func RestartSelf() {
	if runtime.GOOS == "windows" {
		_ = exec.Command("cmd", "/c", "ping -n 2 127.0.0.1 >nul & schtasks /run /tn PFC-Agent").Start()
	}
}
