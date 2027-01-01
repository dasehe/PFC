// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

func TestBlowOutCaseFansFirstThenTheyExtract(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	fan := func(id string, n int) config.FanConfig {
		return config.FanConfig{ID: id, Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: n, MaxPWM: 100, Enabled: true, CurveID: "c"}
	}
	rad, pump, rear, front := fan("rad", 1), fan("pump", 2), fan("rear", 3), fan("front", 4)
	rad.Kind, pump.Kind, rear.Airflow, front.Airflow = calib.KindCPU, calib.KindPump, "exhaust", "intake"
	eng.cfg.Fans = []config.FanConfig{rad, pump, rear, front}
	var seen []map[string]int
	var stages []string
	eng.calSleep = func(context.Context, time.Duration) {
		eng.mu.RLock()
		m := map[string]int{}
		for k, v := range eng.cleaning.powers {
			m[k] = v
		}
		seen, stages = append(seen, m), append(stages, eng.cleaning.Stage)
		eng.mu.RUnlock()
	}
	eng.Step(time.Now())
	if err := eng.StartCleaning(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 500 && eng.CleaningStatus().Active; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	x := eng.CleaningStatus()
	if !x.Done || x.Error != "" || x.Unknown {
		t.Fatalf("%+v", x)
	}
	extracting := false
	lows := map[string]bool{}
	for i, m := range seen {
		if _, ok := m["pump"]; ok {
			t.Fatal("the pump took part")
		}
		for k, v := range m {
			if v < 30 {
				t.Fatalf("%s at %d %%", k, v)
			}
			lows[k] = lows[k] || v == 30
		}
		switch stages[i] {
		case "Blowing the case fans":
			if _, ok := m["rad"]; ok || extracting || m["rear"] != m["front"] {
				t.Fatalf("the case fans go first and together: %v", m)
			}
		default:
			extracting = true
			if m["rear"] != 100 || m["front"] != 30 {
				t.Fatalf("the case is not being emptied during %q: %v", stages[i], m)
			}
		}
	}
	if !extracting || !lows["rad"] || !lows["front"] || !lows["rear"] || stages[len(stages)-1] != "Flushing the case" {
		t.Fatalf("not every fan had its bursts: %v %v", lows, stages)
	}
}
