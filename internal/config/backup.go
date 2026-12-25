// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	BackupFormat   = "pfc-backup-v1"
	maxAutoBackups = 5
)

// BackupEnvelope wraps a full PFC backup with metadata.
type BackupEnvelope struct {
	Format        string         `json:"format"`
	AppVersion    string         `json:"app_version"`
	SchemaVersion int            `json:"schema_version"`
	ExportedAt    string         `json:"exported_at"`
	Host          string         `json:"host"`
	IncludesAuth  bool           `json:"includes_auth"`
	Config        Config         `json:"config"`
	AgentTargets  map[string]any `json:"agent_targets,omitempty"`
}

// WritePreUpdateBackup saves a timestamped copy of config.json in <cfgDir>/backups/
// and retains only the latest maxAutoBackups files.
func WritePreUpdateBackup(cfgPath, appVer string) (string, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(cfgPath), "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	safeVer := strings.NewReplacer("/", "-", "\\", "-", " ", "_").Replace(appVer)
	if safeVer == "" {
		safeVer = "unknown"
	}
	name := fmt.Sprintf("pre-%s-%s.json", safeVer, time.Now().UTC().Format("20060102T150405Z"))
	outPath := filepath.Join(dir, name)
	if err := os.WriteFile(outPath, data, 0o600); err != nil {
		return "", err
	}

	// Rotate old backups
	entries, err := os.ReadDir(dir)
	if err == nil {
		var files []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "pre-") && strings.HasSuffix(e.Name(), ".json") {
				files = append(files, filepath.Join(dir, e.Name()))
			}
		}
		sort.Strings(files)
		for len(files) > maxAutoBackups {
			_ = os.Remove(files[0])
			files = files[1:]
		}
	}
	return outPath, nil
}
