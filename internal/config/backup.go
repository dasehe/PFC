// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"encoding/json"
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

// BackupEnvelope wraps a full PFC system backup with metadata and optional preserved future fields.
type BackupEnvelope struct {
	Format          string         `json:"format"`
	AppVersion      string         `json:"app_version"`
	SchemaVersion   int            `json:"schema_version"`
	ExportedAt      string         `json:"exported_at"`
	Host            string         `json:"host"`
	IncludesAuth    bool           `json:"includes_auth"`
	Config          Config         `json:"config"`
	AgentTargets    map[string]any `json:"agent_targets,omitempty"`
	PreservedFields map[string]any `json:"preserved_fields,omitempty"`
}

var knownTopKeys = map[string]bool{
	"schema_version":  true,
	"server":          true,
	"mode":            true,
	"active_profile":  true,
	"critical_temp_c": true,
	"poll_interval_s": true,
	"fans":            true,
	"vms":             true,
	"gpu_controls":    true,
	"curves":          true,
	"profiles":        true,
	"ui_prefs":        true,
	"alerts":          true,
	"preset":          true,
}

var knownServerKeys = map[string]bool{
	"listen_addr":        true,
	"auth_token":         true,
	"no_auth":            true,
	"guest_enabled":      true,
	"auth_user":          true,
	"auth_password_hash": true,
	"users":              true,

	"shared_agent_token_disabled": true,
	"api_tokens":                  true,
	"tls":                         true,
	"frame_ancestors":             true,
	"cors_origins":                true,
}

// ExtractUnknownFields inspects raw config JSON and returns any top-level or server.* fields
// that the current schema version does not recognize, along with their dotted key names.
func ExtractUnknownFields(rawConfigJSON []byte) (map[string]any, []string) {
	var raw map[string]any
	if err := json.Unmarshal(rawConfigJSON, &raw); err != nil || raw == nil {
		return nil, nil
	}
	extra := map[string]any{}
	var names []string

	for k, v := range raw {
		if k == "server" {
			if srvMap, ok := v.(map[string]any); ok {
				extraSrv := map[string]any{}
				for sk, sv := range srvMap {
					if !knownServerKeys[sk] {
						extraSrv[sk] = sv
						names = append(names, "server."+sk)
					}
				}
				if len(extraSrv) > 0 {
					extra["server"] = extraSrv
				}
			}
			continue
		}
		if !knownTopKeys[k] {
			extra[k] = v
			names = append(names, k)
		}
	}
	sort.Strings(names)
	if len(extra) == 0 {
		return nil, nil
	}
	return extra, names
}

// PreservedFieldsPath returns the sidecar path next to config.json.
func PreservedFieldsPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "preserved_fields.json")
}

// SavePreservedFields merges new unknown fields into preserved_fields.json atomically.
func SavePreservedFields(cfgPath string, incoming map[string]any) error {
	if len(incoming) == 0 {
		return nil
	}
	existing, _ := LoadPreservedFields(cfgPath)
	if existing == nil {
		existing = map[string]any{}
	}
	for k, v := range incoming {
		if k == "server" {
			em, _ := existing["server"].(map[string]any)
			if em == nil {
				em = map[string]any{}
			}
			if im, ok := v.(map[string]any); ok {
				for sk, sv := range im {
					em[sk] = sv
				}
			}
			existing["server"] = em
			continue
		}
		existing[k] = v
	}
	path := PreservedFieldsPath(cfgPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadPreservedFields reads preserved_fields.json if present.
func LoadPreservedFields(cfgPath string) (map[string]any, error) {
	b, err := os.ReadFile(PreservedFieldsPath(cfgPath))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeletePreservedFields removes preserved_fields.json.
func DeletePreservedFields(cfgPath string) error {
	err := os.Remove(PreservedFieldsPath(cfgPath))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ListPreservedFieldNames returns dotted names of all preserved fields and which ones
// are now recognized by the current schema version.
func ListPreservedFieldNames(preserved map[string]any) (all []string, nowSupported []string) {
	for k, v := range preserved {
		if k == "server" {
			if sm, ok := v.(map[string]any); ok {
				for sk := range sm {
					name := "server." + sk
					all = append(all, name)
					if knownServerKeys[sk] {
						nowSupported = append(nowSupported, name)
					}
				}
			}
			continue
		}
		all = append(all, k)
		if knownTopKeys[k] {
			nowSupported = append(nowSupported, k)
		}
	}
	sort.Strings(all)
	sort.Strings(nowSupported)
	return all, nowSupported
}

// MergeSupportedPreservedFields merges only the preserved keys that the current schema now
// recognizes into cfg, returning the applied dotted key names and any remaining unknown keys.
func MergeSupportedPreservedFields(cfg *Config, preserved map[string]any) ([]string, map[string]any, error) {
	if len(preserved) == 0 {
		return nil, nil, nil
	}
	curBytes, err := json.Marshal(cfg)
	if err != nil {
		return nil, nil, err
	}
	var curMap map[string]any
	if err := json.Unmarshal(curBytes, &curMap); err != nil {
		return nil, nil, err
	}

	remaining := map[string]any{}
	var applied []string

	for k, v := range preserved {
		if k == "server" {
			sm, ok := v.(map[string]any)
			if !ok {
				continue
			}
			curSrv, _ := curMap["server"].(map[string]any)
			if curSrv == nil {
				curSrv = map[string]any{}
			}
			remSrv := map[string]any{}
			for sk, sv := range sm {
				if knownServerKeys[sk] {
					curSrv[sk] = sv
					applied = append(applied, "server."+sk)
				} else {
					remSrv[sk] = sv
				}
			}
			curMap["server"] = curSrv
			if len(remSrv) > 0 {
				remaining["server"] = remSrv
			}
			continue
		}
		if knownTopKeys[k] {
			curMap[k] = v
			applied = append(applied, k)
		} else {
			remaining[k] = v
		}
	}

	if len(applied) > 0 {
		mergedBytes, err := json.Marshal(curMap)
		if err != nil {
			return nil, nil, err
		}
		var next Config
		if err := json.Unmarshal(mergedBytes, &next); err != nil {
			return nil, nil, err
		}
		*cfg = next
	}
	sort.Strings(applied)
	return applied, remaining, nil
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
