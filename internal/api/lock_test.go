// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"net/http/httptest"
	"testing"
)

func TestARecordingLocksEveryChange(t *testing.T) {
	for path, want := range map[string]bool{
		"POST /api/v1/preset": true, "POST /api/v1/mode": true, "PUT /api/v1/config": true,
		"POST /api/v1/fans/calibrate": true, "POST /api/v1/fans/identify": true, "POST /api/v1/autosetup/start": true,
		"POST /api/v1/influence": true, "POST /api/v1/loadtest": true, "POST /api/v1/gpus/control": true,
		"POST /api/v1/backup/restore": true, "POST /api/v1/factory-reset": true, "POST /api/v1/update": true,
		"GET /api/v1/config": false, "POST /api/v1/sessions/stop": false, "DELETE /api/v1/sessions/1": false,
		"PUT /api/v1/auth/password": false, "PUT /api/v1/alerts/settings": false, "POST /api/v1/backup/inspect": false,
	} {
		method, p, _ := cut(path)
		if got := changesCooling(httptest.NewRequest(method, p, nil)); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func cut(s string) (string, string, bool) {
	for i := range s {
		if s[i] == ' ' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
