// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
)

func newTestServer(t *testing.T) (*Server, *config.Config) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	hw := hwmon.NewManager(t.TempDir())
	eng := engine.New(cfg, cfgPath, hw)
	srv := NewServer(eng, hw, nil, "v0.9.0-test", nil)
	return srv, cfg
}

func loginCookie(t *testing.T, h http.Handler, user, pass string) *http.Cookie {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login(%s) expected 200, got %d: %s", user, rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookie {
		t.Fatalf("expected session cookie, got %+v", cookies)
	}
	return cookies[0]
}

func TestUIAuthAndTokenToggle(t *testing.T) {
	srv, cfg := newTestServer(t)
	h := srv.Handler()

	// 1. Default credentials must be admin/admin and flagged.
	if !cfg.Server.IsDefaultCredentials() {
		t.Fatalf("expected default credentials flag to be true")
	}

	// 2. Unauthenticated protected endpoint fails.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /status, got %d", rec.Code)
	}

	// 3. Login with wrong password fails.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"wrong"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", rec.Code)
	}

	// 4. Login with default admin/admin succeeds.
	adminCookie := loginCookie(t, h, "admin", "admin")

	// 5. GET /api/v1/config strips secrets and users.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /config, got %d", rec.Code)
	}
	var gotCfg config.Config
	if err := json.Unmarshal(rec.Body.Bytes(), &gotCfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if gotCfg.Server.AuthToken != "" || gotCfg.Server.AuthPasswordHash != "" || len(gotCfg.Server.Users) != 0 {
		t.Fatalf("expected secrets stripped in /config")
	}

	// 6. Telemetry requires Bearer token initially.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/telemetry", bytes.NewBufferString(`{"vm_name":"vm1","os":"linux"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for telemetry without token, got %d", rec.Code)
	}

	// 7. Disable agent token (no_auth=true) via UI settings, change admin password.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/auth/settings", bytes.NewBufferString(`{"no_auth":true,"current_password":"admin","new_password":"new-strong-password"}`))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for auth/settings update, got %d: %s", rec.Code, rec.Body.String())
	}

	// 8. Telemetry now succeeds WITHOUT token.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/telemetry", bytes.NewBufferString(`{"vm_name":"vm1","os":"linux"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for telemetry with no_auth=true, got %d: %s", rec.Code, rec.Body.String())
	}

	// 9. Logout clears session; UI /status returns 401.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", rec.Code)
	}

	// 10. Old password fails, new password succeeds.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"admin"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old password, got %d", rec.Code)
	}
	_ = loginCookie(t, h, "admin", "new-strong-password")
}

func TestRBACUsersAndGuestMode(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	adminCookie := loginCookie(t, h, "admin", "admin")

	// Cannot delete or demote last admin.
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/users/admin", nil)
	req.AddCookie(adminCookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting last admin, got %d", rec.Code)
	}

	// Admin creates a monitor-only user.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/users", bytes.NewBufferString(`{"username":"viewer","password":"pw1","role":"user"}`))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 creating viewer user, got %d: %s", rec.Code, rec.Body.String())
	}

	// Viewer logs in.
	viewerCookie := loginCookie(t, h, "viewer", "pw1")

	// Viewer can read /status.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.AddCookie(viewerCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for viewer /status, got %d", rec.Code)
	}

	// Viewer is forbidden from admin mutations and token endpoint.
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/api/v1/mode", `{"mode":"host"}`},
		{http.MethodGet, "/api/v1/auth/agent-token", ""},
		{http.MethodGet, "/api/v1/auth/users", ""},
	} {
		req = httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		req.AddCookie(viewerCookie)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for viewer %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Viewer can change own password.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/auth/password", bytes.NewBufferString(`{"current_password":"pw1","new_password":"pw2"}`))
	req.AddCookie(viewerCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for viewer self password change, got %d: %s", rec.Code, rec.Body.String())
	}
	_ = loginCookie(t, h, "viewer", "pw2")

	// Admin enables Guest mode.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/auth/settings", bytes.NewBufferString(`{"guest_enabled":true}`))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 enabling guest mode, got %d", rec.Code)
	}

	// Unauthenticated guest can read /status but cannot change mode or password.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for guest /status, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/mode", bytes.NewBufferString(`{"mode":"host"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for guest POST /mode, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPut, "/api/v1/auth/password", bytes.NewBufferString(`{"current_password":"x","new_password":"y"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for guest password change, got %d", rec.Code)
	}

	// Admin deletes viewer user.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/users/viewer", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting viewer user, got %d", rec.Code)
	}
}

func TestBackupInspectRestoreAndPreservedFlow(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	adminCookie := loginCookie(t, h, "admin", "admin")

	// Export without auth strips secrets.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup/export?include_auth=false", nil)
	req.AddCookie(adminCookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 export, got %d", rec.Code)
	}
	var env config.BackupEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if env.Format != config.BackupFormat || env.Config.Server.AuthToken != "" || len(env.Config.Server.Users) != 0 {
		t.Fatalf("expected clean backup without auth")
	}

	// Simulate future backup from schema v2 with unknown fields.
	futureBackup := `{
		"format": "pfc-backup-v1",
		"app_version": "v1.2.0-dev",
		"schema_version": 2,
		"includes_auth": false,
		"config": {
			"schema_version": 2,
			"mode": "host",
			"critical_temp_c": 80,
			"poll_interval_s": 1,
			"future_ai_tuning": true,
			"server": {
				"listen_addr": "0.0.0.0:9876",
				"future_oauth": "github"
			},
			"curves": [{"id":"c1","name":"Saved Curve","combine_mode":"max","points":[{"temp_c":40,"pwm":30}]}],
			"fans": [],
			"profiles": []
		}
	}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/backup/inspect", bytes.NewBufferString(futureBackup))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 inspect, got %d: %s", rec.Code, rec.Body.String())
	}
	var insp struct {
		UnknownFields []string `json:"unknown_fields"`
		IsNewerSchema bool     `json:"is_newer_schema"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &insp)
	if !insp.IsNewerSchema || len(insp.UnknownFields) != 2 {
		t.Fatalf("unexpected inspect result: %+v", insp)
	}

	// Restore future backup -> known fields applied, unknown preserved.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/backup/restore", bytes.NewBufferString(futureBackup))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 restore, got %d: %s", rec.Code, rec.Body.String())
	}
	if srv.eng.Config().Mode != config.ModeHost || len(srv.eng.Config().Curves) != 1 || srv.eng.Config().Curves[0].Name != "Saved Curve" {
		t.Fatalf("expected restored curve and mode")
	}

	// Preserved endpoint lists the 2 future fields.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/backup/preserved", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var pres struct {
		Exists bool     `json:"exists"`
		Fields []string `json:"fields"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pres)
	if !pres.Exists || len(pres.Fields) != 2 {
		t.Fatalf("unexpected preserved response: %+v", pres)
	}

	// User discards preserved fields cleanly.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/backup/preserved", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting preserved fields, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/backup/preserved", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &pres)
	if pres.Exists {
		t.Fatalf("expected preserved fields cleared after DELETE")
	}
}
