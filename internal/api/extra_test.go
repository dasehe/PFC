// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func do(h http.Handler, method, path, body, token string, c *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if c != nil {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func field(rec *httptest.ResponseRecorder, name string) string {
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	s, _ := m[name].(string)
	return s
}

func TestAgentTokensOnlySendTelemetry(t *testing.T) {
	srv, cfg := newTestServer(t)
	h := srv.Handler()
	admin := loginCookie(t, h, "admin", "admin")
	shared := cfg.Server.AuthToken

	if c := do(h, "GET", "/api/v1/config", "", shared, nil).Code; c != 401 {
		t.Fatalf("the agent token must not read the config: %d", c)
	}
	if c := do(h, "PUT", "/api/v1/auth/settings", `{"no_auth":true}`, shared, nil).Code; c != 401 {
		t.Fatalf("the agent token must not administer: %d", c)
	}
	if c := do(h, "POST", "/api/v1/telemetry", `{"vm_name":"a"}`, shared, nil).Code; c != 200 {
		t.Fatalf("shared telemetry: %d", c)
	}
	own := field(do(h, "POST", "/api/v1/vms/a/token", "", "", admin), "token")
	for body, want := range map[string]int{`{"vm_name":"a"}`: 200, `{"vm_name":"b"}`: 403} {
		if c := do(h, "POST", "/api/v1/telemetry", body, own, nil).Code; c != want {
			t.Fatalf("own token with %s: %d", body, c)
		}
	}
	if c := do(h, "POST", "/api/v1/telemetry", `{"vm_name":"a"}`, shared, nil).Code; c != 403 {
		t.Fatalf("shared token impersonated a VM with its own: %d", c)
	}
	if strings.Contains(do(h, "GET", "/api/v1/config", "", "", admin).Body.String(), "token_hash") {
		t.Fatal("token hash leaked")
	}
}

func TestMonitorTokenIsReadOnlyAndIntegrationHeaders(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	admin := loginCookie(t, h, "admin", "admin")
	token := field(do(h, "POST", "/api/v1/auth/tokens", `{"name":"dllm","role":"user"}`, "", admin), "token")

	if field(do(h, "GET", "/api/v1/info", "", "", nil), "product") != "pfc" {
		t.Fatal("info must not need authentication")
	}
	if c := do(h, "GET", "/api/v1/summary", "", token, nil).Code; c != 200 {
		t.Fatalf("summary: %d", c)
	}
	if c := do(h, "POST", "/api/v1/preset", `{"name":"quiet"}`, token, nil).Code; c != 403 {
		t.Fatalf("a monitor token changed something: %d", c)
	}
	if strings.Contains(do(h, "GET", "/api/v1/alerts", "", token, nil).Body.String(), "settings") {
		t.Fatal("notification addresses shown to a monitor")
	}
	if do(h, "GET", "/", "", "", nil).Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("embedding must be off by default")
	}
	if c := do(h, "PUT", "/api/v1/server", `{"frame_ancestors":["http://x; script-src *"]}`, "", admin).Code; c != 400 {
		t.Fatalf("header injection accepted: %d", c)
	}
	do(h, "PUT", "/api/v1/server", `{"frame_ancestors":["http://10.0.0.2:8080"],"cors_origins":["http://10.0.0.2:8080"]}`, "", admin)
	req := httptest.NewRequest("OPTIONS", "/api/v1/summary", nil)
	req.Header.Set("Origin", "http://10.0.0.2:8080")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "10.0.0.2") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	do(h, "DELETE", "/api/v1/auth/tokens/dllm", "", "", admin)
	if c := do(h, "GET", "/api/v1/summary", "", token, nil).Code; c != 401 {
		t.Fatalf("revoked token still works: %d", c)
	}
}
