// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import (
	"testing"
	"time"
)

func TestGPUFansReleasedWhenServerIsLost(t *testing.T) {
	mode := map[string]string{}
	g := &GPUFans{
		Apply:  func(id, m string, _ int) error { mode[id] = m; return nil },
		Expiry: 10 * time.Second,
	}
	t0 := time.Now()
	_ = g.Sync(map[string]GPUDirective{"a": {Mode: "manual", PWM: 30}}, t0)
	_ = g.Lost(t0.Add(5 * time.Second))
	if mode["a"] != "manual" {
		t.Fatal("released too early")
	}
	_ = g.Lost(t0.Add(11 * time.Second))
	if mode["a"] != "auto" {
		t.Fatal("GPU left in manual with the server gone")
	}
	_ = g.Sync(map[string]GPUDirective{"a": {Mode: "manual", PWM: 30}}, t0)
	_ = g.Sync(nil, t0) // control removed on the server
	if mode["a"] != "auto" {
		t.Fatal("GPU left in manual after its control was removed")
	}
}

func TestHotGPUGoesBackToItsDriver(t *testing.T) {
	want := map[string]GPUDirective{"a": {Mode: "manual", PWM: 30}, "b": {Mode: "manual", PWM: 30}}
	got := Guard(want, []GPUInfo{{ID: "a", TempEdgeC: 90}, {ID: "b", TempEdgeC: 60}})
	if got["a"].Mode != "auto" || got["b"].Mode != "manual" {
		t.Fatalf("%+v", got)
	}
}
