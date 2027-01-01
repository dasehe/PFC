// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/updater"
)

const (
	maxBodyBytes     = 4 * 1024 * 1024
	maxLoginFailures = 5
	loginLockout     = time.Minute
)

type loginFailure struct {
	count int
	until time.Time
}

type sessionEntry struct {
	Hash      string // password hash at login: a password change ends the session
	User      string
	Role      string
	ExpiresAt time.Time
}

type Server struct {
	eng          *engine.Engine
	hw           *hwmon.Manager
	mux          *http.ServeMux
	version      string
	onExit       func()
	agentMu      sync.RWMutex
	agentTargets map[string]*updater.ReleaseInfo // "os/arch" -> target release
	sessionMu    sync.RWMutex
	sessions     map[string]sessionEntry
	failures     map[string]loginFailure // by client IP, guarded by sessionMu
}

const (
	sessionCookie = "pfc_session"
	sessionTTL    = 24 * time.Hour
)

func NewServer(eng *engine.Engine, hw *hwmon.Manager, webFS fs.FS, version string, onExit func()) *Server {
	s := &Server{
		eng:          eng,
		hw:           hw,
		mux:          http.NewServeMux(),
		version:      version,
		onExit:       onExit,
		agentTargets: map[string]*updater.ReleaseInfo{},
		sessions:     map[string]sessionEntry{},
		failures:     map[string]loginFailure{},
	}
	if b, err := os.ReadFile(s.agentTargetsFile()); err == nil {
		_ = json.Unmarshal(b, &s.agentTargets)
	}
	s.routes(webFS)
	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		sc := s.eng.Config().Server
		if len(sc.FrameAncestors) > 0 {
			h.Set("Content-Security-Policy", "frame-ancestors 'self' "+strings.Join(sc.FrameAncestors, " "))
		} else {
			h.Set("X-Frame-Options", "DENY")
		}
		if origin := r.Header.Get("Origin"); origin != "" && slices.Contains(sc.CORSOrigins, origin) {
			// Tokens only: cookies are never shared with other sites.
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		s.mux.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) loginBlocked(ip string) bool {
	s.sessionMu.RLock()
	defer s.sessionMu.RUnlock()
	f := s.failures[ip]
	return f.count >= maxLoginFailures && time.Now().Before(f.until)
}

func (s *Server) loginResult(ip string, ok bool) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if ok {
		delete(s.failures, ip)
		return
	}
	s.pruneLocked(time.Now())
	f := s.failures[ip]
	f.count++
	f.until = time.Now().Add(loginLockout)
	s.failures[ip] = f
}

func (s *Server) routes(webFS fs.FS) {
	s.authRoutes()
	s.updateRoutes()
	s.backupRoutes()
	s.resetRoutes()
	s.sessionRoutes()
	s.coolingRoutes()
	s.extraRoutes()

	if webFS != nil {
		fsHandler := http.FileServer(http.FS(webFS))
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			fsHandler.ServeHTTP(w, r)
		})
	}
}

func (s *Server) createSession(acct config.UserAccount) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	sid := hex.EncodeToString(b)
	s.sessionMu.Lock()
	s.pruneLocked(time.Now())
	s.sessions[sid] = sessionEntry{User: acct.Username, Role: acct.Role, Hash: acct.PasswordHash, ExpiresAt: time.Now().Add(sessionTTL)}
	s.sessionMu.Unlock()
	return sid
}

// refreshSession keeps the caller signed in after changing their own password.
func (s *Server) refreshSession(r *http.Request, user string) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return
	}
	sc := s.eng.Config().Server
	idx := sc.FindUser(user)
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if ent, ok := s.sessions[c.Value]; ok && idx >= 0 && ent.User == user {
		ent.Hash = sc.Users[idx].PasswordHash
		s.sessions[c.Value] = ent
	}
}

func (s *Server) authenticatedUser(r *http.Request) (string, string, bool) {
	// 1. Check session cookie (Web UI login)
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		s.sessionMu.RLock()
		ent, ok := s.sessions[c.Value]
		s.sessionMu.RUnlock()
		if ok && time.Now().Before(ent.ExpiresAt) {
			// Re-read the account: deleted, demoted or re-passworded users lose access.
			sc := s.eng.Config().Server
			if idx := sc.FindUser(ent.User); idx >= 0 && sc.Users[idx].PasswordHash == ent.Hash {
				return ent.User, sc.Users[idx].Role, true
			}
		}
		if ok {
			s.sessionMu.Lock()
			delete(s.sessions, c.Value)
			s.sessionMu.Unlock()
		}
	}
	// 2. API tokens. The agent token only sends telemetry: it lives on guests.
	srvCfg := s.eng.Config().Server
	if got := bearer(r); got != "" {
		hash := config.HashToken(got)
		for _, t := range srvCfg.APITokens {
			if subtle.ConstantTimeCompare([]byte(hash), []byte(t.Hash)) == 1 {
				return "token:" + t.Name, t.Role, true
			}
		}
	}
	// 3. Guest mode (read-only Monitor access without login)
	if srvCfg.GuestEnabled {
		return "guest", "guest", true
	}
	return "", "", false
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := s.authenticatedUser(r); !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, role, ok := s.authenticatedUser(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if role != config.RoleAdmin {
			writeError(w, http.StatusForbidden, "admin permission required")
			return
		}
		if name := s.recordingName(); name != "" && changesCooling(r) {
			writeError(w, http.StatusConflict, fmt.Sprintf("%q is being recorded: stop the session before changing anything", name))
			return
		}
		if beforeSetupRefused(r) && !s.eng.SetupDone() {
			writeError(w, http.StatusConflict, "run the All-in-one setup first")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// beforeSetupRefused reports a write that waits for the setup: all but what is
// needed to complete it, to get a configuration back, and to look after the
// installation itself.
func beforeSetupRefused(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	for _, free := range []string{"/api/v1/autosetup/", "/api/v1/fans/identify", "/api/v1/mode", "/api/v1/backup/", "/api/v1/factory-reset", "/api/v1/update", "/api/v1/server", "/api/v1/auth/", "/api/v1/alerts"} {
		if strings.HasPrefix(r.URL.Path, free) {
			return false
		}
	}
	return true
}

// recordingName is the session being recorded, empty if none.
func (s *Server) recordingName() string {
	if st := s.eng.Sessions(); st != nil {
		return st.Recording()
	}
	return ""
}

// changesCooling reports whether a request would alter what a recording is
// measuring: everything that writes, except the recording itself, accounts and
// notifications.
func changesCooling(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	for _, free := range []string{"/api/v1/sessions", "/api/v1/auth/", "/api/v1/alerts", "/api/v1/backup/inspect"} {
		if strings.HasPrefix(r.URL.Path, free) {
			return false
		}
	}
	return true
}

func bearer(r *http.Request) string {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return got
}

type vmKey struct{}

// telemetryAuth accepts the shared agent token or a VM's own token. With the
// latter the request may only speak for that VM.
func (s *Server) telemetryAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.eng.Config()
		if cfg.Server.NoAuth {
			next.ServeHTTP(w, r)
			return
		}
		got := bearer(r)
		if got == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		hash := config.HashToken(got)
		for _, vm := range cfg.VMs {
			if vm.TokenHash != "" && subtle.ConstantTimeCompare([]byte(hash), []byte(vm.TokenHash)) == 1 {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), vmKey{}, vm.Name)))
				return
			}
		}
		shared := cfg.Server.AuthToken
		if !cfg.Server.SharedAgentTokenDisabled && shared != "" && subtle.ConstantTimeCompare([]byte(got), []byte(shared)) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid token")
	})
}

// defaultPasswordBlocks refuses to install packages as root while admin/admin works.
func (s *Server) defaultPasswordBlocks(w http.ResponseWriter) bool {
	sc := s.eng.Config().Server
	if !sc.IsDefaultCredentials() {
		return false
	}
	writeError(w, http.StatusForbidden, "change the default admin password before installing drivers")
	return true
}

func errStatus(err error) int {
	if errors.Is(err, config.ErrInvalid) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func unwrapBackup(raw []byte) (cfgBytes []byte, appVer string, schemaVer int, includesAuth bool, err error) {
	var probe struct {
		Format        string          `json:"format"`
		AppVersion    string          `json:"app_version"`
		SchemaVersion int             `json:"schema_version"`
		IncludesAuth  bool            `json:"includes_auth"`
		Config        json.RawMessage `json:"config"`
	}
	if err = json.Unmarshal(raw, &probe); err != nil {
		return nil, "", 0, false, fmt.Errorf("invalid JSON: %w", err)
	}
	if probe.Format == config.BackupFormat && len(probe.Config) > 0 {
		return probe.Config, probe.AppVersion, probe.SchemaVersion, probe.IncludesAuth, nil
	}
	// Raw config.json fallback
	return raw, "", probe.SchemaVersion, false, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// agentTargetsFile sits next to the configuration.
func (s *Server) agentTargetsFile() string {
	return filepath.Join(s.configDir(), "agent_targets.json")
}

// pruneLocked forgets expired sessions and old failed sign ins. Callers hold
// s.sessionMu.
func (s *Server) pruneLocked(now time.Time) {
	for id, x := range s.sessions {
		if now.After(x.ExpiresAt) {
			delete(s.sessions, id)
		}
	}
	for ip, f := range s.failures {
		if now.After(f.until) {
			delete(s.failures, ip)
		}
	}
}

// agentUpdate is the release a machine was asked to move to and has not yet.
// Once it reports it, the request is over: a newer agent installed by hand
// later is not pulled back.
func (s *Server) agentUpdate(vm, osName, arch, version string) *updater.ReleaseInfo {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	t := s.agentTargets[vm]
	switch {
	case t == nil || t.TagName == "" || !strings.HasSuffix(t.AssetName, updater.AssetName("pfc-agent", osName, arch)):
		return nil
	case t.TagName != version:
		return t
	}
	delete(s.agentTargets, vm)
	if b, err := json.MarshalIndent(s.agentTargets, "", "  "); err == nil {
		_ = os.WriteFile(s.agentTargetsFile(), b, 0o600)
	}
	return nil
}
