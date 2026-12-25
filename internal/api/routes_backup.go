// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/updater"
)

// Routes for backup and restore.
func (s *Server) backupRoutes() {
	s.mux.Handle("GET /api/v1/backup/export", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		includeAuth := r.URL.Query().Get("include_auth") == "true"
		cfg := s.eng.Config()
		if !includeAuth {
			cfg.Server.AuthToken = ""
			cfg.Server.AuthPasswordHash = ""
			cfg.Server.Users = nil
			stripSecrets(&cfg)
			cfg.Alerts = alerts.Settings{}
		}
		host, _ := os.Hostname()
		if host == "" {
			host = "pfc"
		}
		s.agentMu.RLock()
		at := map[string]any{}
		for k, v := range s.agentTargets {
			at[k] = v
		}
		s.agentMu.RUnlock()
		env := config.BackupEnvelope{
			Format:        config.BackupFormat,
			AppVersion:    s.version,
			SchemaVersion: config.CurrentSchemaVersion,
			ExportedAt:    time.Now().UTC().Format(time.RFC3339),
			Host:          host,
			IncludesAuth:  includeAuth,
			Config:        cfg,
			AgentTargets:  at,
		}
		fname := fmt.Sprintf("pfc-backup-%s-%s-%s.json", host, s.version, time.Now().UTC().Format("20060102"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fname))
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(env)
	})))

	s.mux.Handle("POST /api/v1/backup/inspect", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		_, appVer, schemaVer, includesAuth, err := unwrapBackup(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		isNewerSchema := schemaVer > config.CurrentSchemaVersion
		isDowngrade := appVer != "" && updater.CompareVersions(s.version, appVer) < 0
		writeJSON(w, http.StatusOK, map[string]any{
			"app_version":     appVer,
			"schema_version":  schemaVer,
			"current_version": s.version,
			"current_schema":  config.CurrentSchemaVersion,
			"includes_auth":   includesAuth,
			"is_newer_schema": isNewerSchema,
			"is_downgrade":    isDowngrade,
		})
	})))

	s.mux.Handle("POST /api/v1/backup/restore", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		cfgBytes, _, _, includesAuth, err := unwrapBackup(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var next config.Config
		if err := json.Unmarshal(cfgBytes, &next); err != nil {
			writeError(w, http.StatusBadRequest, "invalid config JSON: "+err.Error())
			return
		}
		preBackup, _ := config.WritePreUpdateBackup(s.eng.ConfigPath(), s.version)

		// Preserve existing auth settings unless backup explicitly includes auth.
		cur := s.eng.Config()
		if !includesAuth {
			next.Server.AuthToken = cur.Server.AuthToken
			next.Server.AuthUser = cur.Server.AuthUser
			next.Server.AuthPasswordHash = cur.Server.AuthPasswordHash
			next.Server.Users = cur.Server.Users
			next.Server.NoAuth = cur.Server.NoAuth
			next.Server.GuestEnabled = cur.Server.GuestEnabled
		}
		next.SchemaVersion = config.CurrentSchemaVersion
		noAuth, guest := next.Server.NoAuth, next.Server.GuestEnabled // UpdateConfig keeps the current ones
		if err := s.eng.UpdateConfig(&next); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		if includesAuth {
			_ = s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
				sc.NoAuth = noAuth
				sc.GuestEnabled = guest
				if next.Server.AuthToken != "" {
					sc.AuthToken = next.Server.AuthToken
				}
				if len(next.Server.Users) > 0 {
					sc.Users = next.Server.Users
				}
				sc.EnsureUsers()
				return nil
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"pre_backup": preBackup,
		})
	})))
}
