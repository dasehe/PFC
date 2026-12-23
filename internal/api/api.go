// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"crypto/subtle"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/updater"
)

type Server struct {
	eng     *engine.Engine
	hw      *hwmon.Manager
	mux     *http.ServeMux
	version string
	onExit  func()
}

func NewServer(eng *engine.Engine, hw *hwmon.Manager, webFS fs.FS, version string, onExit func()) *Server {
	s := &Server{
		eng:     eng,
		hw:      hw,
		mux:     http.NewServeMux(),
		version: version,
		onExit:  onExit,
	}
	s.routes(webFS)
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes(webFS fs.FS) {
	s.mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.version})
	})

	s.mux.Handle("GET /api/v1/update/check", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch := r.URL.Query().Get("channel")
		if ch != "dev" {
			ch = "stable"
		}
		rel, err := updater.Check(updater.DefaultRepo, ch)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"current_version": s.version,
			"channel":         ch,
			"latest":          rel,
		})
	})))

	s.mux.Handle("POST /api/v1/update", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Channel string `json:"channel"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Channel != "dev" {
			body.Channel = "stable"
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
		writeJSON(w, http.StatusOK, map[string]any{"updated_to": rel.TagName, "restarting": true})
		if s.onExit != nil {
			go func() {
				time.Sleep(500 * time.Millisecond)
				s.onExit()
			}()
		}
	})))

	s.mux.Handle("GET /api/v1/status", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.eng.Status())
	})))

	s.mux.Handle("GET /api/v1/hardware", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snap, err := s.hw.Discover()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, snap)
	})))

	s.mux.Handle("GET /api/v1/config", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.eng.Config()
		cfg.Server.AuthToken = "" // never leak token in GET config
		writeJSON(w, http.StatusOK, cfg)
	})))

	s.mux.Handle("PUT /api/v1/config", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var next config.Config
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.eng.UpdateConfig(&next); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
	})))

	s.mux.Handle("POST /api/v1/mode", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode config.Mode `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		switch body.Mode {
		case config.ModeBIOS, config.ModeHost, config.ModeVMAssisted, config.ModeManual:
		default:
			writeError(w, http.StatusBadRequest, "invalid mode")
			return
		}
		if err := s.eng.SetMode(body.Mode); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mode": body.Mode})
	})))

	s.mux.Handle("POST /api/v1/profiles/{id}/activate", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.eng.ActivateProfile(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"active_profile": id})
	})))

	s.mux.Handle("POST /api/v1/telemetry", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			VMName         string            `json:"vm_name"`
			OS             string            `json:"os"`
			TTLSeconds     int               `json:"ttl_seconds"`
			DesiredProfile string            `json:"desired_profile"`
			Sensors        []engine.VMSensor `json:"sensors"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.VMName == "" {
			writeError(w, http.StatusBadRequest, "vm_name is required")
			return
		}
		ttl := time.Duration(body.TTLSeconds) * time.Second
		s.eng.IngestTelemetry(body.VMName, body.OS, body.DesiredProfile, ttl, body.Sensors, time.Now())
		writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
	})))

	if webFS != nil {
		s.mux.Handle("/", http.FileServer(http.FS(webFS)))
	}
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := s.eng.Config().Server.AuthToken
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		hdr := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(hdr, prefix) {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		got := strings.TrimPrefix(hdr, prefix)
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeError(w, http.StatusUnauthorized, "invalid token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
