// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"testing"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/sessions"
)

func TestReplayFollowsTheCurveWithItsSmoothing(t *testing.T) {
	curve := config.CurveConfig{ID: "c", RampUpPctPerS: 5, Points: []config.CurvePoint{{TempC: 40, PWM: 20}, {TempC: 80, PWM: 100}}}
	var samples []sessions.Sample
	for i := range 20 {
		temp := 40.0
		if i >= 5 {
			temp = 80
		}
		samples = append(samples, sessions.Sample{T: int64(100 + 2*i), Temps: map[string]float64{sessions.Hottest: temp}})
	}
	got := Replay(curve, samples)
	if got[0] != 20 || got[5] != 30 || got[19] != 100 {
		t.Fatalf("%v", got)
	}
}
