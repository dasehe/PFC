// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/updater"
)

// Routes for self update.
func (s *Server) updateRoutes() {
	s.mux.Handle("GET /api/v1/update/check", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch := r.URL.Query().Get("channel")
		devRel, devErr := updater.Check(updater.DefaultRepo, "dev")
		stableRel, stableErr := updater.Check(updater.DefaultRepo, "stable")
		if ch != "" {
			rel := stableRel
			err := stableErr
			if ch == "dev" {
				rel = devRel
				err = devErr
			}
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"current_version": s.version,
				"channel":         ch,
				"latest":          rel,
				"dev":             devRel,
				"stable":          stableRel,
			})
			return
		}

		type agentStatus struct {
			VMName         string               `json:"vm_name"`
			OS             string               `json:"os"`
			Arch           string               `json:"arch"`
			CurrentVersion string               `json:"current_version"`
			Dev            *updater.ReleaseInfo `json:"dev,omitempty"`
			Stable         *updater.ReleaseInfo `json:"stable,omitempty"`
		}
		agents := []agentStatus{}
		for _, vm := range s.eng.Status().VMs {
			arch := vm.Arch
			if arch == "" {
				arch = "amd64"
			}
			asset := updater.AssetName("pfc-agent", vm.OS, arch)
			aDev, _ := updater.CheckAsset(updater.DefaultRepo, "dev", asset)
			aStable, _ := updater.CheckAsset(updater.DefaultRepo, "stable", asset)
			agents = append(agents, agentStatus{
				VMName:         vm.VMName,
				OS:             vm.OS,
				Arch:           arch,
				CurrentVersion: vm.Version,
				Dev:            aDev,
				Stable:         aStable,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"server": map[string]any{
				"current_version": s.version,
				"dev":             devRel,
				"stable":          stableRel,
			},
			"agents": agents,
		})
	})))

	s.mux.Handle("POST /api/v1/update", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Channel string `json:"channel"`
			Target  string `json:"target"` // "server", "agents", or "all" (default)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Channel != "dev" {
			body.Channel = "stable"
		}
		if body.Target == "" {
			body.Target = "all"
		}

		updatedAgents := map[string]string{}
		// Always save an automatic pre-update backup of config.json before applying any update.
		preBackup, _ := config.WritePreUpdateBackup(s.eng.ConfigPath(), s.version)
		_ = preBackup
		if body.Target == "agents" || body.Target == "all" {
			vms := s.eng.Status().VMs
			s.agentMu.Lock()
			for _, vm := range vms {
				arch := vm.Arch
				if arch == "" {
					arch = "amd64"
				}
				asset := updater.AssetName("pfc-agent", vm.OS, arch)
				if rel, err := updater.CheckAsset(updater.DefaultRepo, body.Channel, asset); err == nil {
					s.agentTargets[vm.OS+"/"+arch] = rel
					updatedAgents[vm.VMName] = rel.TagName
				}
			}
			if b, err := json.MarshalIndent(s.agentTargets, "", "  "); err == nil {
				_ = os.WriteFile(s.agentTargetsFile(), b, 0o600)
			}
			s.agentMu.Unlock()
		}

		if body.Target == "agents" {
			writeJSON(w, http.StatusOK, map[string]any{"agent_targets": updatedAgents, "restarting": false})
			return
		}

		rel, err := updater.Check(updater.DefaultRepo, body.Channel)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		if err := updater.Apply(rel); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"updated_to": rel.TagName, "agent_targets": updatedAgents, "restarting": true})
		if s.onExit != nil {
			go func() {
				time.Sleep(500 * time.Millisecond)
				s.onExit()
			}()
		}
	})))
}
