// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/dasehe/pfc/internal/config"
)

// Routes for sessions, users and tokens.
func (s *Server) authRoutes() {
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
}
