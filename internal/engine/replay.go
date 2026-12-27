// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/sessions"
)

// Replay says what power a curve would have asked for, moment by moment, over
// the temperatures of a recording, with the same smoothing the fans follow.
func Replay(curve config.CurveConfig, samples []sessions.Sample) []int {
	out := make([]int, 0, len(samples))
	st := &fanRuntimeState{}
	var last int64
	for _, s := range samples {
		t, ok := s.Temps[sessions.Hottest]
		if !ok {
			out = append(out, 0)
			continue
		}
		dt := 2.0
		if last > 0 && s.T > last {
			dt = float64(s.T - last)
		}
		last = s.T
		out = append(out, evalCurveWithSmoothing(curve, st.smooth(t, curve.ResponseS, dt), st, dt))
	}
	return out
}
