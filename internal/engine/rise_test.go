// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"testing"

	"github.com/dasehe/pfc/internal/config"
)

func TestACalmCurveStillAnswersASuddenRise(t *testing.T) {
	curve := config.CurveConfig{ID: "r", ResponseS: 30, RampUpPctPerS: 5, RampDnPctPerS: 2, HysteresisC: 3,
		Points: []config.CurvePoint{{TempC: 60, PWM: 40}, {TempC: 75, PWM: 65}, {TempC: 82, PWM: 100}}}
	st := &fanRuntimeState{}
	for range 30 {
		st.follow(curve, 49, 85, 2)
	}
	if got := st.follow(curve, 56, 85, 2); got != 40 {
		t.Fatalf("a small spike moved the fan: %d", got)
	}
	if got := st.follow(curve, 83, 85, 2); got != 100 {
		t.Fatalf("close to the emergency the fan is at %d", got)
	}
	// Further from it, a rise that stays is followed closely, still ramped.
	st = &fanRuntimeState{}
	st.follow(curve, 49, 85, 2)
	if got := st.follow(curve, 74, 85, 2); got != 40 {
		t.Fatalf("one reading moved the fan: %d", got)
	}
	var got int
	for range 4 {
		got = st.follow(curve, 74, 85, 2)
	}
	if got < 50 {
		t.Fatalf("slow to answer a lasting rise: %d", got)
	}
}
