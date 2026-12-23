// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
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

// Check queries GitHub Releases for the latest release matching channel ("dev" or "stable").
func Check(repo, channel string) (*ReleaseInfo, error) {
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

	wantAsset := fmt.Sprintf("pfc-server-%s-%s", runtime.GOOS, runtime.GOARCH)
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
				}, nil
			}
		}
	}
	return nil, fmt.Errorf("no %s release found with asset %s", channel, wantAsset)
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

	// Verify ELF magic on Linux.
	if runtime.GOOS == "linux" {
		hdr := make([]byte, 4)
		rf, err := os.Open(tmpPath)
		if err == nil {
			_, _ = rf.Read(hdr)
			_ = rf.Close()
		}
		if !strings.HasPrefix(string(hdr), "\x7fELF") {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("downloaded file is not a valid ELF binary")
		}
	}

	return os.Rename(tmpPath, exePath)
}
