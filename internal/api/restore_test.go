// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"strings"
	"testing"
)

func TestRestoreWithAuthBringsBackUsersTokensAndSettings(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	admin := loginCookie(t, h, "admin", "admin")
	do(h, "POST", "/api/v1/auth/users", `{"username":"ana","password":"pw","role":"user"}`, "", admin)
	token := field(do(h, "POST", "/api/v1/auth/tokens", `{"name":"panel","role":"user"}`, "", admin), "token")
	vm := field(do(h, "POST", "/api/v1/vms/guest/token", "", "", admin), "token")
	do(h, "PUT", "/api/v1/alerts/settings", `{"webhook_url":"http://h/x?a=1&b=2"}`, "", admin)
	do(h, "PUT", "/api/v1/server", `{"cors_origins":["http://panel:8080"]}`, "", admin)
	full := do(h, "GET", "/api/v1/backup/export?include_auth=true", "", "", admin).Body.String()
	plain := do(h, "GET", "/api/v1/backup/export", "", "", admin).Body.String()

	wipe := func() {
		do(h, "DELETE", "/api/v1/auth/users/ana", "", "", admin)
		do(h, "DELETE", "/api/v1/auth/tokens/panel", "", "", admin)
		do(h, "DELETE", "/api/v1/vms/guest", "", "", admin)
		do(h, "PUT", "/api/v1/alerts/settings", `{}`, "", admin)
		do(h, "PUT", "/api/v1/server", `{"cors_origins":[]}`, "", admin)
	}
	state := func() (users, summary int, hook, cors string) {
		users = strings.Count(do(h, "GET", "/api/v1/auth/users", "", "", admin).Body.String(), "username")
		summary = do(h, "GET", "/api/v1/summary", "", token, nil).Code
		hook = srv.eng.AlertSettings().WebhookURL
		cors = do(h, "GET", "/api/v1/server", "", "", admin).Body.String()
		return
	}

	// Without auth the running accounts and settings stay as they are.
	wipe()
	do(h, "POST", "/api/v1/backup/restore", plain, "", admin)
	if users, code, _, _ := state(); users != 1 || code != 401 {
		t.Fatalf("a backup without auth changed accounts: %d %d", users, code)
	}

	if c := do(h, "POST", "/api/v1/backup/restore", full, "", admin).Code; c != 200 {
		t.Fatalf("restore: %d", c)
	}
	users, code, hook, cors := state()
	if users != 2 || code != 200 || !strings.Contains(hook, `a=1&b=2`) || !strings.Contains(cors, "panel:8080") {
		t.Fatalf("not restored: users=%d token=%d hook=%s cors=%s", users, code, hook, cors)
	}
	if c := do(h, "POST", "/api/v1/telemetry", `{"vm_name":"guest"}`, vm, nil).Code; c != 200 {
		t.Fatalf("VM token not restored: %d", c)
	}
}
