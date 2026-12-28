// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/config"
)

// Two fans on a machine that slowly warms up: only the first one cools.
func TestInfluenceTellsWhichFanCools(t *testing.T) {
	r := newRig(t)
	r.write("name", "coretemp")
	r.write("pwm2", "128")
	r.write("pwm2_enable", "5")
	r.write("fan2_input", "900")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	eng.cfg.Fans[0].Driver = "coretemp"
	eng.cfg.Fans = append(eng.cfg.Fans, config.FanConfig{ID: "g", Name: "Other", Driver: "coretemp", DevicePath: "hwmon0", PWMChannel: 2, MaxPWM: 100, Enabled: true, CurveID: "c"})
	now := time.Now()
	eng.Step(now)
	eng.burn = func(context.Context) {}
	drift := 0
	eng.calSleep = func(context.Context, time.Duration) {
		drift += 5 // thousandths per reading
		temp := 70000 + drift
		if r.read("pwm1") == "255" {
			temp -= 4000
		}
		r.write("temp1_input", strconv.Itoa(temp))
		now = now.Add(loadStep)
		eng.Step(now)
	}
	if err := eng.StartInfluence(true); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartInfluence(true); err == nil {
		t.Fatal("two at once")
	}
	var st Influence
	for range 3000 {
		if st = eng.InfluenceStatus(); st.Done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Error != "" || len(st.Effects) != 2 {
		t.Fatalf("%+v", st)
	}
	a, b := st.Effects[0], st.Effects[1]
	if a.Change["CPU"] > -3.5 || len(a.Helps) != 1 || b.Change["CPU"] < -0.5 || len(b.Helps) != 0 {
		t.Fatalf("%+v %+v noise %v", a, b, st.Noise)
	}
}
