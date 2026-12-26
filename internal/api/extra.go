// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/tlsutil"
)

// APIVersion is bumped only when a documented field changes meaning or goes away.
const APIVersion = 2

func stripSecrets(cfg *config.Config) {
	cfg.Server.APITokens = nil
	for i := range cfg.VMs {
		cfg.VMs[i].TokenHash = ""
	}
}

func (s *Server) hasOwnToken(vm string) bool {
	for _, v := range s.eng.Config().VMs {
		if v.Name == vm {
			return v.TokenHash != ""
		}
	}
	return false
}

// TLSDefaults fills the unset TLS paths relative to the config directory.
func TLSDefaults(t config.TLSConfig, dir string) config.TLSConfig {
	if t.Addr == "" {
		t.Addr = ":9877"
	}
	if t.CertFile == "" {
		t.CertFile = dir + "/tls/cert.pem"
	}
	if t.KeyFile == "" {
		t.KeyFile = dir + "/tls/key.pem"
	}
	return t
}

func validOrigin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		s == u.Scheme+"://"+u.Host && !strings.ContainsAny(s, " ;,'\"*")
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (s *Server) fingerprint() string {
	sc := s.eng.Config().Server
	if !sc.TLS.Enabled {
		return ""
	}
	t := TLSDefaults(sc.TLS, s.configDir())
	cert, err := tlsutil.Ensure(t.CertFile, t.KeyFile)
	if err != nil {
		return ""
	}
	return tlsutil.Fingerprint(cert)
}

func (s *Server) configDir() string {
	p := s.eng.ConfigPath()
	return p[:max(0, strings.LastIndexByte(p, '/'))]
}

func (s *Server) extraRoutes() {
	admin := func(pattern string, f http.HandlerFunc) { s.mux.Handle(pattern, s.requireAdmin(f)) }
	read := func(pattern string, f http.HandlerFunc) { s.mux.Handle(pattern, s.auth(f)) }
	fail := func(w http.ResponseWriter, err error) bool {
		if err != nil {
			writeError(w, errStatus(err), err.Error())
		}
		return err != nil
	}

	// ---- integration
	s.mux.HandleFunc("GET /api/v1/info", func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		writeJSON(w, http.StatusOK, map[string]any{
			"product": "pfc", "api": APIVersion, "version": s.version, "host": host,
			"capabilities": []string{"summary", "history", "alerts", "presets", "embed", "api-tokens"},
		})
	})
	read("GET /api/v1/summary", func(w http.ResponseWriter, r *http.Request) {
		st, cfg := s.eng.Status(), s.eng.Config()
		host, _ := os.Hostname()
		type temp struct {
			Name  string  `json:"name"`
			TempC float64 `json:"temp_c"`
		}
		type fan struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Kind  string `json:"kind"`
			RPM   int    `json:"rpm"`
			PWM   int    `json:"pwm_pct"`
			Error string `json:"error,omitempty"`
		}
		temps := []temp{}
		cpu := 0.0
		for _, t := range st.Temps {
			if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && t.TempC > cpu {
				cpu = t.TempC
			}
		}
		if cpu > 0 {
			temps = append(temps, temp{"CPU", cpu})
		}
		for name, vm := range st.VMs {
			for _, g := range vm.GPUs {
				temps = append(temps, temp{name + " " + g.Name, g.TempEdgeC})
			}
		}
		slices.SortFunc(temps, func(a, b temp) int { return strings.Compare(a.Name, b.Name) })
		fans := []fan{}
		for _, f := range st.Fans {
			kind := "fan"
			for _, c := range cfg.Fans {
				if c.ID == f.ID && c.Kind != "" {
					kind = c.Kind
				}
			}
			fans = append(fans, fan{f.ID, f.Name, kind, f.RPM, f.TargetPWM, f.LastError})
		}
		active := []string{}
		if a := s.eng.Alerts(); a != nil {
			_, active, _ = a.Snapshot()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"api": APIVersion, "host": host, "version": s.version, "mode": st.Mode, "preset": cfg.Preset,
			"fail_safe": st.FailSafe, "temps": temps, "fans": fans, "alerts": active, "updated_at": st.UpdatedAt,
		})
	})
	admin("GET /api/v1/server", func(w http.ResponseWriter, r *http.Request) {
		sc := s.eng.Config().Server
		writeJSON(w, http.StatusOK, map[string]any{
			"tls_enabled": sc.TLS.Enabled, "tls_addr": TLSDefaults(sc.TLS, s.configDir()).Addr,
			"https_only": sc.TLS.HTTPSOnly, "fingerprint": s.fingerprint(),
			"frame_ancestors": append([]string{}, sc.FrameAncestors...), "cors_origins": append([]string{}, sc.CORSOrigins...),
			"shared_agent_token_disabled": sc.SharedAgentTokenDisabled,
		})
	})
	admin("PUT /api/v1/server", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TLSEnabled     *bool     `json:"tls_enabled"`
			HTTPSOnly      *bool     `json:"https_only"`
			FrameAncestors *[]string `json:"frame_ancestors"`
			CORSOrigins    *[]string `json:"cors_origins"`
			SharedDisabled *bool     `json:"shared_agent_token_disabled"`
		}
		if !decode(w, r, &body) {
			return
		}
		for _, list := range []*[]string{body.FrameAncestors, body.CORSOrigins} {
			if list == nil {
				continue
			}
			for _, o := range *list {
				if !validOrigin(o) {
					writeError(w, http.StatusBadRequest, "not an origin like http://host:port: "+o)
					return
				}
			}
		}
		before := s.eng.Config().Server.TLS
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			if body.TLSEnabled != nil {
				sc.TLS.Enabled = *body.TLSEnabled
			}
			if body.HTTPSOnly != nil {
				sc.TLS.HTTPSOnly = *body.HTTPSOnly
			}
			if body.FrameAncestors != nil {
				sc.FrameAncestors = *body.FrameAncestors
			}
			if body.CORSOrigins != nil {
				sc.CORSOrigins = *body.CORSOrigins
			}
			if body.SharedDisabled != nil {
				sc.SharedAgentTokenDisabled = *body.SharedDisabled
			}
			return nil
		})
		if fail(w, err) {
			return
		}
		restart := s.eng.Config().Server.TLS != before
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restarting": restart, "fingerprint": s.fingerprint()})
		if restart && s.onExit != nil {
			go func() {
				time.Sleep(500 * time.Millisecond)
				s.onExit() // systemd or OpenRC starts it again with the new listeners
			}()
		}
	})

	// ---- API tokens
	admin("GET /api/v1/auth/tokens", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]string{}
		for _, t := range s.eng.Config().Server.APITokens {
			out = append(out, map[string]string{"name": t.Name, "role": t.Role, "created": t.Created})
		}
		writeJSON(w, http.StatusOK, out)
	})
	admin("POST /api/v1/auth/tokens", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name, Role string }
		if !decode(w, r, &body) {
			return
		}
		body.Name = config.CleanName(strings.TrimSpace(body.Name))
		if body.Role != config.RoleAdmin {
			body.Role = config.RoleUser
		}
		if body.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		token := config.GenerateToken()
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			if slices.ContainsFunc(sc.APITokens, func(t config.APIToken) bool { return t.Name == body.Name }) {
				return os.ErrExist
			}
			sc.APITokens = append(slices.Clone(sc.APITokens), config.APIToken{Name: body.Name, Role: body.Role,
				Hash: config.HashToken(token), Created: time.Now().UTC().Format(time.RFC3339)})
			return nil
		})
		if os.IsExist(err) {
			writeError(w, http.StatusConflict, "a token with that name exists")
			return
		}
		if fail(w, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"name": body.Name, "role": body.Role, "token": token})
	})
	admin("DELETE /api/v1/auth/tokens/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		err := s.eng.UpdateAuthSettings(func(sc *config.ServerConfig) error {
			sc.APITokens = slices.DeleteFunc(slices.Clone(sc.APITokens), func(t config.APIToken) bool { return t.Name == name })
			return nil
		})
		if !fail(w, err) {
			writeJSON(w, http.StatusOK, map[string]string{"deleted": name})
		}
	})
	admin("POST /api/v1/vms/{name}/token", func(w http.ResponseWriter, r *http.Request) {
		name := config.CleanName(strings.TrimSpace(r.PathValue("name")))
		if name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		token := config.GenerateToken()
		if !fail(w, s.eng.SetVMToken(name, config.HashToken(token))) {
			writeJSON(w, http.StatusOK, map[string]string{"vm_name": name, "token": token, "fingerprint": s.fingerprint()})
		}
	})

	// ---- alerts, history, presets
	read("GET /api/v1/alerts", func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{"events": []alerts.Event{}, "active": []string{}}
		if a := s.eng.Alerts(); a != nil {
			events, active, lastErr := a.Snapshot()
			resp["events"], resp["active"] = events, active
			if _, role, _ := s.authenticatedUser(r); role == config.RoleAdmin {
				resp["settings"], resp["last_error"] = s.eng.AlertSettings(), lastErr
			}
		}
		writeJSON(w, http.StatusOK, resp)
	})
	admin("PUT /api/v1/alerts/settings", func(w http.ResponseWriter, r *http.Request) {
		var body alerts.Settings
		if decode(w, r, &body) && !fail(w, s.eng.SetAlertSettings(body)) {
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	})
	admin("POST /api/v1/alerts/test", func(w http.ResponseWriter, r *http.Request) {
		a := s.eng.Alerts()
		if a == nil || s.eng.AlertSettings() == (alerts.Settings{}) {
			writeError(w, http.StatusBadRequest, "save a notification address first")
			return
		}
		if err := a.Test(); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	read("GET /api/v1/history", func(w http.ResponseWriter, r *http.Request) {
		spans := map[string]time.Duration{"10s": 10 * time.Second, "30s": 30 * time.Second, "1m": time.Minute, "5m": 5 * time.Minute, "10m": 10 * time.Minute, "30m": 30 * time.Minute, "1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}
		span, ok := spans[r.URL.Query().Get("range")]
		if !ok {
			span = time.Hour
		}
		h := s.eng.History()
		if h == nil {
			writeJSON(w, http.StatusOK, map[string]any{"samples": []any{}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"samples": h.Range(time.Now(), span)})
	})
	admin("POST /api/v1/preset", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if decode(w, r, &body) && !fail(w, s.eng.ApplyPreset(body.Name)) {
			s.eng.Step(time.Now())
			writeJSON(w, http.StatusOK, map[string]string{"preset": body.Name})
		}
	})
}
