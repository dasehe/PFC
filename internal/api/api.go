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
	"github.com/dasehe/pfc/internal/alerts"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dasehe/pfc/internal/autosetup"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/telemetry"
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
	agentTargetsFile = "/etc/pfc/agent_targets.json"
	sessionCookie    = "pfc_session"
	sessionTTL       = 24 * time.Hour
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
	if b, err := os.ReadFile(agentTargetsFile); err == nil {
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
	f := s.failures[ip]
	if !f.until.IsZero() && time.Now().After(f.until) {
		f.count = 0
	}
	f.count++
	f.until = time.Now().Add(loginLockout)
	s.failures[ip] = f
}

func (s *Server) routes(webFS fs.FS) {
	s.mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"version": s.version,
			"host":    host,
		})
	})

	s.mux.Handle("GET /api/v1/auth/agent-token", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvCfg := s.eng.Config().Server
		writeJSON(w, http.StatusOK, map[string]any{
			"no_auth":    srvCfg.NoAuth,
			"auth_token": srvCfg.AuthToken,
		})
	})))

	s.mux.HandleFunc("GET /api/v1/auth/status", func(w http.ResponseWriter, r *http.Request) {
		srvCfg := s.eng.Config().Server
		user, role, ok := s.authenticatedUser(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated":    ok,
			"user":             user,
			"role":             role,
			"auth_user":        user,
			"no_auth":          srvCfg.NoAuth,
			"guest_enabled":    srvCfg.GuestEnabled,
			"has_token":        srvCfg.AuthToken != "",
			"default_password": srvCfg.IsDefaultCredentials(),
		})
	})

	s.mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ip := clientIP(r)
		if s.loginBlocked(ip) {
			writeError(w, http.StatusTooManyRequests, "too many failed sign-ins, wait a minute")
			return
		}
		srvCfg := s.eng.Config().Server
		srvCfg.EnsureUsers()
		acct, ok := srvCfg.AuthenticateUser(body.Username, body.Password)
		s.loginResult(ip, ok)
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid username or password")
			return
		}
		sid := s.createSession(acct)
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookie,
			Value:    sid,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   r.TLS != nil,
			MaxAge:   int(sessionTTL.Seconds()),
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"user":             acct.Username,
			"role":             acct.Role,
			"default_password": srvCfg.IsDefaultCredentials(),
		})
	})

	s.mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			s.sessionMu.Lock()
			delete(s.sessions, c.Value)
			s.sessionMu.Unlock()
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookie,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// Any logged-in non-guest user can change their own password.
	s.mux.Handle("PUT /api/v1/auth/password", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, role, ok := s.authenticatedUser(r)
		if !ok || role == "guest" {
			writeError(w, http.StatusUnauthorized, "sign in required to change password")
			return
		}
		var body struct {
			CurrentPassword string `json:"current_password"`
			NewPassword     string `json:"new_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.NewPassword == "" {
			writeError(w, http.StatusBadRequest, "new_password is required")
			return
		}
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			sc.EnsureUsers()
			if _, valid := sc.AuthenticateUser(user, body.CurrentPassword); !valid {
				return os.ErrPermission
			}
			idx := sc.FindUser(user)
			sc.Users[idx].PasswordHash = config.HashPassword(body.NewPassword)
			if sc.Users[idx].Username == sc.AuthUser {
				sc.AuthPasswordHash = sc.Users[idx].PasswordHash
			}
			return nil
		})
		if err != nil {
			if os.IsPermission(err) {
				writeError(w, http.StatusForbidden, "current password is incorrect")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.refreshSession(r, user)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"default_password": s.eng.Config().Server.IsDefaultCredentials(),
		})
	}))

	s.mux.Handle("PUT /api/v1/auth/settings", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			NoAuth          *bool  `json:"no_auth"`
			GuestEnabled    *bool  `json:"guest_enabled"`
			RegenerateToken bool   `json:"regenerate_token"`
			Username        string `json:"username"`
			CurrentPassword string `json:"current_password"`
			NewPassword     string `json:"new_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		curUser, _, _ := s.authenticatedUser(r)
		var newToken string
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			sc.EnsureUsers()
			if body.NoAuth != nil {
				sc.NoAuth = *body.NoAuth
				if !sc.NoAuth && sc.AuthToken == "" {
					sc.AuthToken = config.GenerateToken()
					newToken = sc.AuthToken
				}
			}
			if body.GuestEnabled != nil {
				sc.GuestEnabled = *body.GuestEnabled
			}
			if body.RegenerateToken {
				sc.AuthToken = config.GenerateToken()
				newToken = sc.AuthToken
			}
			if body.NewPassword != "" {
				if _, ok := sc.AuthenticateUser(curUser, body.CurrentPassword); !ok {
					return os.ErrPermission
				}
				idx := sc.FindUser(curUser)
				sc.Users[idx].PasswordHash = config.HashPassword(body.NewPassword)
				if sc.Users[idx].Username == sc.AuthUser {
					sc.AuthPasswordHash = sc.Users[idx].PasswordHash
				}
			}
			return nil
		})
		if err != nil {
			if os.IsPermission(err) {
				writeError(w, http.StatusForbidden, "current password is incorrect")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if body.NewPassword != "" {
			s.refreshSession(r, curUser)
		}
		srvCfg := s.eng.Config().Server
		resp := map[string]any{
			"ok":               true,
			"auth_user":        curUser,
			"no_auth":          srvCfg.NoAuth,
			"guest_enabled":    srvCfg.GuestEnabled,
			"has_token":        srvCfg.AuthToken != "",
			"default_password": srvCfg.IsDefaultCredentials(),
		}
		if newToken != "" {
			resp["auth_token"] = newToken
		}
		writeJSON(w, http.StatusOK, resp)
	})))

	// Admin-only user management CRUD.
	s.mux.Handle("GET /api/v1/auth/users", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvCfg := s.eng.Config().Server
		srvCfg.EnsureUsers()
		type userView struct {
			Username string `json:"username"`
			Role     string `json:"role"`
		}
		out := make([]userView, 0, len(srvCfg.Users))
		for _, u := range srvCfg.Users {
			out = append(out, userView{Username: u.Username, Role: u.Role})
		}
		writeJSON(w, http.StatusOK, out)
	})))

	s.mux.Handle("POST /api/v1/auth/users", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Role     string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		body.Username = config.CleanName(strings.TrimSpace(body.Username))
		if body.Username == "" || body.Password == "" {
			writeError(w, http.StatusBadRequest, "username and password are required")
			return
		}
		if body.Role != config.RoleAdmin {
			body.Role = config.RoleUser
		}
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			sc.EnsureUsers()
			if sc.FindUser(body.Username) >= 0 {
				return os.ErrExist
			}
			sc.Users = append(sc.Users, config.UserAccount{
				Username:     body.Username,
				Role:         body.Role,
				PasswordHash: config.HashPassword(body.Password),
			})
			return nil
		})
		if err != nil {
			if os.IsExist(err) {
				writeError(w, http.StatusConflict, "user already exists")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"username": body.Username, "role": body.Role})
	})))

	s.mux.Handle("PUT /api/v1/auth/users/{username}", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := r.PathValue("username")
		var body struct {
			Role     string `json:"role"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var updated config.UserAccount
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			sc.EnsureUsers()
			idx := sc.FindUser(target)
			if idx < 0 {
				return os.ErrNotExist
			}
			if body.Role == config.RoleAdmin || body.Role == config.RoleUser {
				if sc.Users[idx].Role == config.RoleAdmin && body.Role == config.RoleUser && sc.AdminCount() <= 1 {
					return os.ErrInvalid
				}
				sc.Users[idx].Role = body.Role
			}
			if body.Password != "" {
				sc.Users[idx].PasswordHash = config.HashPassword(body.Password)
				if sc.Users[idx].Username == sc.AuthUser {
					sc.AuthPasswordHash = sc.Users[idx].PasswordHash
				}
			}
			updated = sc.Users[idx]
			return nil
		})
		if err != nil {
			switch {
			case os.IsNotExist(err):
				writeError(w, http.StatusNotFound, "user not found")
			case err == os.ErrInvalid:
				writeError(w, http.StatusConflict, "cannot demote the last admin user")
			default:
				writeError(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"username": updated.Username, "role": updated.Role})
	})))

	s.mux.Handle("DELETE /api/v1/auth/users/{username}", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := r.PathValue("username")
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			sc.EnsureUsers()
			idx := sc.FindUser(target)
			if idx < 0 {
				return os.ErrNotExist
			}
			if sc.Users[idx].Role == config.RoleAdmin && sc.AdminCount() <= 1 {
				return os.ErrInvalid
			}
			sc.Users = append(sc.Users[:idx], sc.Users[idx+1:]...)
			return nil
		})
		if err != nil {
			switch {
			case os.IsNotExist(err):
				writeError(w, http.StatusNotFound, "user not found")
			case err == os.ErrInvalid:
				writeError(w, http.StatusConflict, "cannot delete the last admin user")
			default:
				writeError(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": target})
	})))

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
				_ = os.WriteFile(agentTargetsFile, b, 0o600)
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
		preserved, _ := config.LoadPreservedFields(s.eng.ConfigPath())
		env := config.BackupEnvelope{
			Format:          config.BackupFormat,
			AppVersion:      s.version,
			SchemaVersion:   config.CurrentSchemaVersion,
			ExportedAt:      time.Now().UTC().Format(time.RFC3339),
			Host:            host,
			IncludesAuth:    includeAuth,
			Config:          cfg,
			AgentTargets:    at,
			PreservedFields: preserved,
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
		cfgBytes, appVer, schemaVer, includesAuth, err := unwrapBackup(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		_, unknown := config.ExtractUnknownFields(cfgBytes)
		isNewerSchema := schemaVer > config.CurrentSchemaVersion
		isDowngrade := appVer != "" && updater.CompareVersions(s.version, appVer) < 0
		writeJSON(w, http.StatusOK, map[string]any{
			"app_version":     appVer,
			"schema_version":  schemaVer,
			"current_version": s.version,
			"current_schema":  config.CurrentSchemaVersion,
			"includes_auth":   includesAuth,
			"unknown_fields":  unknown,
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

		unknownMap, unknownNames := config.ExtractUnknownFields(cfgBytes)
		// Also carry forward any preserved_fields already bundled in a BackupEnvelope.
		var envCheck struct {
			PreservedFields map[string]any `json:"preserved_fields"`
		}
		if json.Unmarshal(raw, &envCheck) == nil && len(envCheck.PreservedFields) > 0 {
			if unknownMap == nil {
				unknownMap = map[string]any{}
			}
			for k, v := range envCheck.PreservedFields {
				unknownMap[k] = v
			}
		}
		if len(unknownMap) > 0 {
			_ = config.SavePreservedFields(s.eng.ConfigPath(), unknownMap)
		}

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
		if unknownNames == nil {
			unknownNames = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"pre_backup":       preBackup,
			"preserved_fields": unknownNames,
		})
	})))

	s.mux.Handle("GET /api/v1/backup/preserved", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		preserved, err := config.LoadPreservedFields(s.eng.ConfigPath())
		if err != nil || len(preserved) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{
				"exists":        false,
				"fields":        []string{},
				"now_supported": []string{},
			})
			return
		}
		all, nowSupported := config.ListPreservedFieldNames(preserved)
		if all == nil {
			all = []string{}
		}
		if nowSupported == nil {
			nowSupported = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"exists":        true,
			"fields":        all,
			"now_supported": nowSupported,
		})
	})))

	s.mux.Handle("POST /api/v1/backup/preserved/apply", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		preserved, err := config.LoadPreservedFields(s.eng.ConfigPath())
		if err != nil || len(preserved) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "applied": []string{}, "remaining": []string{}})
			return
		}
		cfg := s.eng.Config()
		applied, remaining, err := config.MergeSupportedPreservedFields(&cfg, preserved)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if len(applied) > 0 {
			if err := s.eng.UpdateConfig(&cfg); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		_ = config.DeletePreservedFields(s.eng.ConfigPath())
		var remNames []string
		if len(remaining) > 0 {
			_ = config.SavePreservedFields(s.eng.ConfigPath(), remaining)
			remNames, _ = config.ListPreservedFieldNames(remaining)
		}
		if applied == nil {
			applied = []string{}
		}
		if remNames == nil {
			remNames = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"applied":   applied,
			"remaining": remNames,
		})
	})))

	s.mux.Handle("DELETE /api/v1/backup/preserved", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := config.DeletePreservedFields(s.eng.ConfigPath()); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true})
	})))

	s.mux.Handle("GET /api/v1/autosetup/diagnose", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, autosetup.Diagnose(s.hw))
	})))

	s.mux.Handle("POST /api/v1/autosetup/install-driver", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ActionID string `json:"action_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ActionID == "" {
			writeError(w, http.StatusBadRequest, "action_id is required")
			return
		}
		if s.defaultPasswordBlocks(w) {
			return
		}
		out, err := autosetup.RunAction(r.Context(), body.ActionID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":     false,
				"error":  err.Error(),
				"output": out,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"output": out,
			"report": autosetup.Diagnose(s.hw),
		})
	})))

	s.mux.Handle("POST /api/v1/autosetup/start", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			InstallDrivers bool `json:"install_drivers"`
			Calibrate      bool `json:"calibrate"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.InstallDrivers && s.defaultPasswordBlocks(w) {
			return
		}
		if err := s.eng.StartAutoSetup(body.InstallDrivers, body.Calibrate); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.eng.AutoSetupStatus())
	})))

	s.mux.Handle("GET /api/v1/autosetup/status", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := s.eng.AutoSetupStatus()
		if st == nil {
			writeJSON(w, http.StatusOK, map[string]any{"active": false, "done": false, "log": []string{}})
			return
		}
		writeJSON(w, http.StatusOK, st)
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
		cfg.Server.AuthToken = ""        // never leak token in GET config
		cfg.Server.AuthPasswordHash = "" // never leak password hash
		cfg.Server.Users = nil           // never leak user password hashes
		stripSecrets(&cfg)
		if _, role, _ := s.authenticatedUser(r); role != config.RoleAdmin {
			cfg.Alerts = alerts.Settings{} // notification URLs can embed secrets
		}
		writeJSON(w, http.StatusOK, cfg)
	})))

	s.mux.Handle("PUT /api/v1/config", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var next config.Config
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.eng.UpdateConfig(&next); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
	})))

	s.mux.Handle("POST /api/v1/mode", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	s.mux.Handle("POST /api/v1/profiles", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		if body.ID == "" {
			body.ID = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(body.Name), " ", "-"))
		}
		prof, err := s.eng.SaveProfile(body.ID, body.Name)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, prof)
	})))

	s.mux.Handle("DELETE /api/v1/profiles/{id}", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.eng.DeleteProfile(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
	})))

	s.mux.Handle("POST /api/v1/profiles/{id}/activate", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.eng.ActivateProfile(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"active_profile": id})
	})))

	s.mux.Handle("POST /api/v1/fans/calibrate", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			FanID string `json:"fan_id"`
			Stop  bool   `json:"stop"`
		}
		err := json.NewDecoder(r.Body).Decode(&body)
		if err == nil && body.Stop {
			s.eng.StopCalibrate()
			writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
			return
		}
		if err != nil || body.FanID == "" {
			writeError(w, http.StatusBadRequest, "fan_id is required")
			return
		}
		if err := s.eng.StartCalibrate(body.FanID); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "calibrating", "fan_id": body.FanID})
	})))

	s.mux.Handle("POST /api/v1/fans/identify", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Driver     string `json:"driver"`
			DevicePath string `json:"device_path"`
			PWMChannel int    `json:"pwm_channel"`
			TestPWM    int    `json:"test_pwm"`
			DurationS  int    `json:"duration_s"`
			Stop       bool   `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Stop {
			s.eng.StopIdentify()
			writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
			return
		}
		if body.Driver == "" || body.PWMChannel <= 0 {
			writeError(w, http.StatusBadRequest, "driver and pwm_channel are required")
			return
		}
		dur := time.Duration(body.DurationS) * time.Second
		s.eng.StartIdentify(body.Driver, body.DevicePath, body.PWMChannel, body.TestPWM, dur, time.Now())
		writeJSON(w, http.StatusOK, s.eng.Status().Identify)
	})))

	s.mux.Handle("POST /api/v1/vms", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var vm config.VMConfig
		if err := json.NewDecoder(r.Body).Decode(&vm); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if vm.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		if err := s.eng.UpsertVM(vm); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, vm)
	})))

	s.mux.Handle("DELETE /api/v1/vms/{name}", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if err := s.eng.RemoveVM(name); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": name})
	})))

	s.mux.Handle("POST /api/v1/gpus/control", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ctrl config.GPUControlConfig
		if err := json.NewDecoder(r.Body).Decode(&ctrl); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if ctrl.ID == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		if err := s.eng.SetGPUControl(ctrl); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.eng.Step(time.Now())
		writeJSON(w, http.StatusOK, ctrl)
	})))

	s.mux.Handle("POST /api/v1/telemetry", s.telemetryAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			VMName         string              `json:"vm_name"`
			OS             string              `json:"os"`
			Arch           string              `json:"arch"`
			Version        string              `json:"version"`
			TTLSeconds     int                 `json:"ttl_seconds"`
			DesiredProfile string              `json:"desired_profile"`
			Sensors        []engine.VMSensor   `json:"sensors"`
			GPUs           []telemetry.GPUInfo `json:"gpus"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.VMName == "" {
			writeError(w, http.StatusBadRequest, "vm_name is required")
			return
		}
		body.VMName = config.CleanName(body.VMName)
		if bound, ok := r.Context().Value(vmKey{}).(string); ok && bound != body.VMName {
			writeError(w, http.StatusForbidden, "this token belongs to another VM: "+bound)
			return
		}
		// A VM that has its own token is not impersonated with the shared one.
		if _, own := r.Context().Value(vmKey{}).(string); !own && s.hasOwnToken(body.VMName) {
			writeError(w, http.StatusForbidden, "this VM must use its own token")
			return
		}
		ttl := time.Duration(body.TTLSeconds) * time.Second
		s.eng.IngestTelemetry(body.VMName, body.OS, body.Arch, body.Version, body.DesiredProfile, ttl, body.Sensors, body.GPUs, time.Now())

		resp := map[string]any{"status": "accepted"}
		if gt := s.eng.GPUTargetsForVM(body.VMName); len(gt) > 0 {
			resp["gpu_targets"] = gt
		}
		arch := body.Arch
		if arch == "" {
			arch = "amd64"
		}
		s.agentMu.RLock()
		target := s.agentTargets[body.OS+"/"+arch]
		s.agentMu.RUnlock()
		if target != nil && target.TagName != "" && target.TagName != body.Version {
			resp["update"] = target
		}
		writeJSON(w, http.StatusOK, resp)
	})))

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
		next.ServeHTTP(w, r)
	})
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
