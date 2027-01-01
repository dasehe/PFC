// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func call(h http.Handler, method, path, body string, c *http.Cookie) int {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestDeletedUserLosesSessionAndOwnPasswordChangeKeepsIt(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	admin := loginCookie(t, h, "admin", "admin")
	call(h, "POST", "/api/v1/auth/users", `{"username":"bob","password":"pw","role":"admin"}`, admin)
	bob := loginCookie(t, h, "bob", "pw")

	if c := call(h, "PUT", "/api/v1/auth/password", `{"current_password":"pw","new_password":"pw2"}`, bob); c != 200 {
		t.Fatalf("change password: %d", c)
	}
	if c := call(h, "GET", "/api/v1/status", "", bob); c != 200 {
		t.Fatalf("own session must survive, got %d", c)
	}
	call(h, "DELETE", "/api/v1/auth/users/bob", "", admin)
	if c := call(h, "GET", "/api/v1/status", "", bob); c != 401 {
		t.Fatalf("deleted user still signed in: %d", c)
	}
}

func TestLoginLockoutAndDefaultPasswordGuard(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	admin := loginCookie(t, h, "admin", "admin")
	if c := call(h, "POST", "/api/v1/autosetup/install-driver", `{"action_id":"modprobe_it87"}`, admin); c != 403 {
		t.Fatalf("default password must not install drivers, got %d", c)
	}
	for range maxLoginFailures {
		call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"no"}`, nil)
	}
	if c := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"admin"}`, nil); c != 429 {
		t.Fatalf("expected lockout, got %d", c)
	}
}

func TestNothingIsDrivenBeforeTheSetup(t *testing.T) {
	for path, refused := range map[string]bool{
		"PUT /api/v1/config": true, "POST /api/v1/preset": true, "POST /api/v1/sessions": true, "POST /api/v1/autotune": true,
		"POST /api/v1/profiles": true, "POST /api/v1/gpus/control": true, "POST /api/v1/fans/calibrate": true,
		"GET /api/v1/config": false, "POST /api/v1/autosetup/start": false, "POST /api/v1/fans/identify": false,
		"POST /api/v1/backup/restore": false, "POST /api/v1/update": false, "PUT /api/v1/auth/password": false,
	} {
		method, p, _ := cut(path)
		if got := beforeSetupRefused(httptest.NewRequest(method, p, nil)); got != refused {
			t.Errorf("%s: %v", path, got)
		}
	}
}
