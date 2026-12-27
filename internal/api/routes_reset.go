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

// resetWord must be typed to confirm a factory reset.
const resetWord = "RESET"

func (s *Server) resetRoutes() {
	s.mux.Handle("POST /api/v1/factory-reset", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Confirm string `json:"confirm"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Confirm != resetWord {
			writeError(w, http.StatusBadRequest, "type "+resetWord+" to confirm")
			return
		}
		copyPath, _ := config.WritePreUpdateBackup(s.eng.ConfigPath(), s.version)
		tls := s.eng.Config().Server.TLS
		if err := s.eng.FactoryReset(); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		s.sessionMu.Lock()
		s.sessions, s.failures = map[string]sessionEntry{}, map[string]loginFailure{}
		s.sessionMu.Unlock()
		s.agentMu.Lock()
		s.agentTargets = map[string]*updater.ReleaseInfo{}
		_ = os.Remove(s.agentTargetsFile())
		s.agentMu.Unlock()
		if s.onExit != nil && s.eng.Config().Server.TLS != tls {
			defer func() {
				go func() {
					time.Sleep(500 * time.Millisecond)
					s.onExit() // the listeners only change on start
				}()
			}()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "previous_config": copyPath})
	})))
}
