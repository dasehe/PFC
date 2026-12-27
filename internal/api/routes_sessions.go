// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/sessions"
)

// Recording of play and work sessions, and what they say about the cooling.
func (s *Server) sessionRoutes() {
	store := func(w http.ResponseWriter) *sessions.Store {
		st := s.eng.Sessions()
		if st == nil {
			writeError(w, http.StatusServiceUnavailable, "sessions are not available")
		}
		return st
	}
	fail := func(w http.ResponseWriter, err error) {
		status := http.StatusConflict
		if errors.Is(err, sessions.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
	}
	target := func(r *http.Request, key string) float64 {
		if v, err := strconv.ParseFloat(r.URL.Query().Get(key), 64); err == nil && v >= 40 && v <= 110 {
			return v
		}
		return 75
	}
	s.mux.Handle("GET /api/v1/sessions", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st := store(w); st != nil {
			writeJSON(w, http.StatusOK, map[string]any{"sessions": st.List()})
		}
	})))
	s.mux.Handle("POST /api/v1/sessions", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name  string `json:"name"`
			Learn bool   `json:"learn"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if st := store(w); st != nil {
			cfg := s.eng.Config()
			behaviour, learn := cfg.Preset, body.Learn
			if cfg.Mode == config.ModeBIOS { // the motherboard decides
				behaviour, learn = "", false
			}
			x, err := st.Start(time.Now(), body.Name, behaviour, learn)
			if err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, x)
		}
	})))
	s.mux.Handle("POST /api/v1/sessions/stop", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st := store(w); st != nil {
			x, err := st.Stop()
			if err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, x)
		}
	})))
	s.mux.Handle("GET /api/v1/sessions/{id}", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st := store(w); st != nil {
			x, err := st.Get(r.PathValue("id"))
			if err != nil {
				fail(w, err)
				return
			}
			report := sessions.Analyse(x, sessions.Targets{CPU: target(r, "cpu"), GPU: target(r, "gpu")})
			x.Samples = sessions.Thin(x.Samples)
			writeJSON(w, http.StatusOK, map[string]any{"session": x, "report": report})
		}
	})))
	// What a curve would have done over a recording.
	s.mux.Handle("POST /api/v1/sessions/{id}/replay", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Curve config.CurveConfig `json:"curve"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Curve.Points) == 0 {
			writeError(w, http.StatusBadRequest, "a curve with points is needed")
			return
		}
		if st := store(w); st != nil {
			x, err := st.Get(r.PathValue("id"))
			if err != nil {
				fail(w, err)
				return
			}
			slices.SortFunc(body.Curve.Points, func(a, b config.CurvePoint) int { return cmp.Compare(a.TempC, b.TempC) })
			power := engine.Replay(body.Curve, x.Samples)
			thin := sessions.Thin(x.Samples)
			points := make([][2]int64, 0, len(thin))
			j := 0
			for _, p := range thin {
				for x.Samples[j].T < p.T {
					j++
				}
				points = append(points, [2]int64{p.T - x.Start, int64(power[j])})
			}
			sum := 0
			for _, v := range power {
				sum += v
			}
			writeJSON(w, http.StatusOK, map[string]any{"points": points, "average_pct": sum / max(1, len(power))})
		}
	})))

	s.mux.Handle("GET /api/v1/games", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st := store(w); st != nil {
			writeJSON(w, http.StatusOK, map[string]any{"games": st.Games()})
		}
	})))
	s.mux.Handle("GET /api/v1/games/report", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st := store(w); st != nil {
			recordings := st.Recordings(r.URL.Query().Get("name"))
			if len(recordings) == 0 {
				fail(w, sessions.ErrNotFound)
				return
			}
			report := sessions.Judge(recordings, sessions.Targets{CPU: target(r, "cpu"), GPU: target(r, "gpu")})
			writeJSON(w, http.StatusOK, map[string]any{"name": recordings[0].Name, "report": report})
		}
	})))

	s.mux.Handle("DELETE /api/v1/sessions/{id}", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st := store(w); st != nil {
			if err := st.Delete(r.PathValue("id")); err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	})))
}
