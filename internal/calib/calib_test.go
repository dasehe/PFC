// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package calib

import (
	"context"
	"errors"
	"testing"
	"time"
)

// sim is a fan with inertia, hysteresis between stop and start, and optional noise.
type sim struct {
	stop, start, sat, max, floor int
	noTach, glitch, fixed        bool
	duty, rpm, reads, lowest     int
}

func (s *sim) target() int {
	switch {
	case s.fixed:
		return s.max
	case s.duty < s.stop && s.floor == 0:
		return 0
	case s.rpm == 0 && s.duty < s.start && s.floor == 0:
		return 0
	}
	d := min(s.duty, s.sat)
	return max(s.floor, s.max*(d+10)/(s.sat+10))
}

func (s *sim) fan() Fan {
	s.lowest = 100
	return Fan{
		Set: func(d int) error { s.duty = d; s.lowest = min(s.lowest, d); return nil },
		Read: func() int {
			if s.noTach {
				return 0
			}
			s.reads++
			if s.glitch && s.duty >= 60 && s.reads%3 == 0 {
				return 38310
			}
			return s.rpm
		},
		Sleep: func(context.Context, time.Duration) {
			t := s.target()
			s.rpm += (t - s.rpm) * 3 / 4
			if d := t - s.rpm; d > -20 && d < 20 {
				s.rpm = t
			}
		},
	}
}

func near(got, want, tol int) bool { return got >= want-tol && got <= want+tol }

func TestNormalFanStopAndStart(t *testing.T) {
	s := &sim{stop: 17, start: 29, sat: 90, max: 1500}
	r, err := Run(context.Background(), s.fan(), KindFan)
	if err != nil {
		t.Fatal(err)
	}
	if !r.CanStop || r.StopPWM != 17 || r.StartPWM != 29 || !near(r.MaxRPM, 1500, 20) || !near(r.EffMax, 87, 4) || r.ErrorPct > 5 || !r.Controllable {
		t.Fatalf("%+v", r)
	}
}

func TestGlitchingTachometerIsFiltered(t *testing.T) {
	s := &sim{stop: 17, start: 29, sat: 100, max: 1200, glitch: true}
	r, err := Run(context.Background(), s.fan(), KindFan)
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.MaxRPM, 1200, 30) || !r.NoisyTach {
		t.Fatalf("glitches leaked into the result: %+v", r)
	}
}

func TestFanThatNeverStops(t *testing.T) {
	s := &sim{floor: 560, sat: 100, max: 3000}
	r, err := Run(context.Background(), s.fan(), KindFan)
	if err != nil {
		t.Fatal(err)
	}
	if r.CanStop || r.StopPWM != 0 || r.StartPWM != 0 || !near(r.MinRPM, 560, 20) || r.EffMin < 5 {
		t.Fatalf("%+v", r)
	}
}

func TestPumpIsNeverTakenBelowItsFloor(t *testing.T) {
	s := &sim{floor: 800, sat: 100, max: 2800}
	r, err := Run(context.Background(), s.fan(), KindPump)
	if err != nil {
		t.Fatal(err)
	}
	if s.lowest < PumpFloor || r.Kind != KindPump || !near(r.MaxRPM, 2800, 30) {
		t.Fatalf("lowest duty %d: %+v", s.lowest, r)
	}
}

func TestMissingTachometerAndFixedSpeed(t *testing.T) {
	s := &sim{noTach: true, sat: 100, max: 1000}
	if _, err := Run(context.Background(), s.fan(), KindFan); !errors.Is(err, ErrNoTachometer) {
		t.Fatalf("expected no tachometer, got %v", err)
	}
	s = &sim{fixed: true, sat: 100, max: 1000, rpm: 1000}
	r, err := Run(context.Background(), s.fan(), KindFan)
	if err != nil || r.Controllable {
		t.Fatalf("a fixed speed fan must be reported: %v %+v", err, r)
	}
}

func TestCancelStopsWriting(t *testing.T) {
	s := &sim{stop: 17, start: 29, sat: 100, max: 1500}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("too hot"))
	if _, err := Run(ctx, s.fan(), KindFan); err == nil || err.Error() != "too hot" || s.duty != 0 {
		t.Fatalf("err=%v duty=%d", err, s.duty)
	}
}

func TestSteppedFanIsNotRescaled(t *testing.T) {
	duty, rpm := 0, 0
	fan := Fan{
		Set:  func(d int) error { duty = d; return nil },
		Read: func() int { return rpm },
		Sleep: func(context.Context, time.Duration) {
			switch {
			case duty < 30:
				rpm = 775
			case duty < 78:
				rpm = 1595
			default:
				rpm = 3280
			}
		},
	}
	r, err := Run(context.Background(), fan, KindFan)
	if err != nil || r.Levels != 3 || r.EffMin != 0 || r.EffMax != 100 || r.CanStop {
		t.Fatalf("%v %+v", err, r)
	}
}

// A Dell-like fan: three speeds, about 11 s before it reacts to a new duty and
// then 90 RPM per second, as measured on an OptiPlex 7060.
func TestSlowControllerIsGivenTimeToReact(t *testing.T) {
	level := func(duty int) int {
		switch {
		case duty <= 25:
			return 775
		case duty <= 75:
			return 1600
		}
		return 3290
	}
	duty, want, rpm := 20, 775, 775
	var waited, changedAt time.Duration
	r, err := Run(context.Background(), Fan{
		Set: func(d int) error {
			if level(d) != level(duty) {
				changedAt = waited
			}
			duty = d
			return nil
		},
		Read: func() int { return rpm },
		Sleep: func(_ context.Context, d time.Duration) {
			for ; d > 0; d -= 500 * time.Millisecond {
				waited += 500 * time.Millisecond
				if waited-changedAt >= 11*time.Second {
					want = level(duty)
				}
				if rpm < want {
					rpm = min(want, rpm+45)
				} else {
					rpm = max(want, rpm-45)
				}
			}
		},
	}, KindFan)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Table {
		if !near(p.RPM, level(p.PWM), 60) {
			t.Fatalf("at %d%%: %d, want %d (%+v)", p.PWM, p.RPM, level(p.PWM), r.Table)
		}
	}
	if r.MaxRPM != 3290 || r.Levels != 3 || r.NoisyTach || r.ErrorPct > 5 {
		t.Fatalf("%+v", r)
	}
	t.Logf("simulated calibration: %v", waited)
}

func TestOneWildReadingDoesNotRepeatTheWholeTable(t *testing.T) {
	table := map[int]int{}
	for d := 0; d <= 100; d += 5 {
		table[d] = 300 + d*10
	}
	table[25] = 2400 // wrong: faster than everything above it
	reads := map[int]int{}
	duty := 0
	r := &run{ctx: context.Background(), result: &Result{}, settle: time.Second, fan: Fan{
		Set:   func(d int) error { duty = d; reads[d]++; return nil },
		Read:  func() int { return 300 + duty*10 },
		Sleep: func(context.Context, time.Duration) {},
	}}
	if err := r.recheck(table); err != nil {
		t.Fatal(err)
	}
	if table[25] != 550 || reads[25] != 1 || len(reads) != 2 {
		t.Fatalf("table[25]=%d, duties driven %v", table[25], reads)
	}
}

func TestPumpThatStallsAboveTheFloorIsKeptAboveIt(t *testing.T) {
	// Factory limit: this pump stands still under 40 % and needs 45 % to start.
	s := &sim{stop: 40, start: 45, sat: 100, max: 2800}
	r, err := Run(context.Background(), s.fan(), KindPump)
	if err != nil {
		t.Fatal(err)
	}
	if r.CanStop || r.StallPWM != 35 || r.StopPWM != 40 || r.SafeMinimum() != 45 || s.rpm == 0 || r.MinRPM == 0 {
		t.Fatalf("rpm %d, %+v", s.rpm, r)
	}
}

// Seen on an it8689: at 17 %, under its stop point, the fan was still coasting
// at 635 RPM when read again.
func TestNothingSpinsBelowTheStopPoint(t *testing.T) {
	s := &sim{stop: 18, start: 22, sat: 100, max: 1300}
	f := s.fan()
	coasting := f.Read
	f.Read = func() int {
		if s.duty == 17 {
			return 635
		}
		return coasting()
	}
	r, err := Run(context.Background(), f, KindFan)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Table {
		if p.PWM < r.StopPWM && p.RPM != 0 {
			t.Fatalf("%d %% reads %d below the stop point %d: %+v", p.PWM, p.RPM, r.StopPWM, r.Table)
		}
	}
}
