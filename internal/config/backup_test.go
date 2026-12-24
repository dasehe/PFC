// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractAndPreserveUnknownFields(t *testing.T) {
	raw := []byte(`{
		"schema_version": 2,
		"mode": "host",
		"future_fan_boost": true,
		"server": {
			"listen_addr": "0.0.0.0:9876",
			"future_sso": "oidc"
		}
	}`)
	extra, names := ExtractUnknownFields(raw)
	if len(names) != 2 || names[0] != "future_fan_boost" || names[1] != "server.future_sso" {
		t.Fatalf("unexpected unknown field names: %v", names)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := SavePreservedFields(cfgPath, extra); err != nil {
		t.Fatalf("save preserved: %v", err)
	}
	loaded, err := LoadPreservedFields(cfgPath)
	if err != nil {
		t.Fatalf("load preserved: %v", err)
	}
	all, supported := ListPreservedFieldNames(loaded)
	if len(all) != 2 || len(supported) != 0 {
		t.Fatalf("expected 2 preserved & 0 supported, got all=%v supported=%v", all, supported)
	}

	// Simulate merging when a preserved key IS supported by current schema.
	cfg := DefaultConfig()
	applied, remaining, err := MergeSupportedPreservedFields(cfg, map[string]any{
		"critical_temp_c":  77.5,
		"future_fan_boost": true,
	})
	if err != nil {
		t.Fatalf("merge preserved: %v", err)
	}
	if len(applied) != 1 || applied[0] != "critical_temp_c" || cfg.CriticalTempC != 77.5 {
		t.Fatalf("expected critical_temp_c=77.5 applied, got %v (%.1f)", applied, cfg.CriticalTempC)
	}
	if _, ok := remaining["future_fan_boost"]; !ok {
		t.Fatalf("expected future_fan_boost to remain preserved")
	}

	if err := DeletePreservedFields(cfgPath); err != nil {
		t.Fatalf("delete preserved: %v", err)
	}
	if _, err := LoadPreservedFields(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("expected preserved file deleted")
	}
}

func TestWritePreUpdateBackupRotation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := Save(cfgPath, DefaultConfig()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	for i := 0; i < 7; i++ {
		if _, err := WritePreUpdateBackup(cfgPath, fmt.Sprintf("v0.9.%d", i)); err != nil {
			t.Fatalf("write backup %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("read backups dir: %v", err)
	}
	if len(entries) != maxAutoBackups {
		t.Fatalf("expected %d rotated backups, got %d", maxAutoBackups, len(entries))
	}
}
