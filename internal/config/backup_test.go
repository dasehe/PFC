// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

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
