// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package alerts

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConditionsSettleNotifyOnceAndResolve(t *testing.T) {
	got := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer srv.Close()
	m := New(func() Settings { return Settings{WebhookURL: srv.URL} })
	t0 := time.Now()
	stall := map[string]Condition{"fan:a": {Message: "fan a stalled"}}

	m.Update(t0, stall)
	if ev, _, _ := m.Snapshot(); len(ev) != 0 {
		t.Fatal("a momentary glitch must not notify")
	}
	for _, s := range []int{11, 12, 13} {
		m.Update(t0.Add(time.Duration(s)*time.Second), stall)
	}
	m.Update(t0.Add(20*time.Second), nil)
	m.Update(t0.Add(31*time.Second), nil)
	ev, active, _ := m.Snapshot()
	if len(ev) != 2 || !ev[0].Resolved || len(active) != 0 {
		t.Fatalf("%+v %v", ev, active)
	}
	for range 2 {
		select {
		case body := <-got:
			if !strings.Contains(body, "fan a stalled") {
				t.Fatal(body)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("notification not delivered")
		}
	}
}
