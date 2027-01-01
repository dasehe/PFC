// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"path/filepath"
	"testing"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/updater"
)

func TestAnUpdateIsAskedOnce(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.SetupDone = true
	eng := engine.New(cfg, filepath.Join(dir, "config.json"), hwmon.NewManager(dir))
	s := &Server{eng: eng, agentTargets: map[string]*updater.ReleaseInfo{
		"vZ": {TagName: "v1.0.0", AssetName: updater.AssetName("pfc-agent", "linux", "amd64")},
	}}
	if s.agentUpdate("vZ", "linux", "amd64", "v0.9.0") == nil || s.agentUpdate("other", "linux", "amd64", "v0.9.0") != nil {
		t.Fatal("asked of the wrong machine")
	}
	if s.agentUpdate("vZ", "windows", "amd64", "v0.9.0") != nil {
		t.Fatal("wrong system")
	}
	if s.agentUpdate("vZ", "linux", "amd64", "v1.0.0") != nil {
		t.Fatal("already there")
	}
	if s.agentUpdate("vZ", "linux", "amd64", "v1.1.0") != nil {
		t.Fatal("a newer agent was pulled back")
	}
}
