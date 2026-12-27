// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"strings"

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
		t, ok := replayTemp(curve, s.Temps)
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

// replayTemp is what a curve would have read from a recording, which keeps the
// processor, each card and the hottest of them.
func replayTemp(curve config.CurveConfig, temps map[string]float64) (float64, bool) {
	cpu, cards := false, false
	for _, src := range curve.Sources {
		switch {
		case src.Source == "host" && (strings.HasPrefix(src.SensorID, "k10temp") || strings.HasPrefix(src.SensorID, "coretemp") || strings.HasPrefix(src.SensorID, "zenpower")):
			cpu = true
		case src.Source == config.SourceGuestGPUs || strings.HasPrefix(src.Source, "vm:"):
			cards = true
		}
	}
	var values []float64
	if v, ok := temps["CPU"]; ok && cpu {
		values = append(values, v)
	}
	for name, v := range temps {
		if cards && strings.HasPrefix(name, "GPU ") {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		v, ok := temps[sessions.Hottest]
		return v, ok
	}
	sum, top := 0.0, values[0]
	for _, v := range values {
		sum, top = sum+v, max(top, v)
	}
	if curve.CombineMode == "avg" {
		return sum / float64(len(values)), true
	}
	return top, true
}
