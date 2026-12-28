// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Package calib measures how a fan or pump really responds to its PWM duty.
package calib

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// Fan kinds.
const (
	KindFan  = "fan"
	KindPump = "pump"
	KindCPU  = "cpu" // the fan of the processor's cooler
)

const (
	// PumpFloor is the lowest duty a pump is ever driven at, calibration included.
	PumpFloor = 30
	// PumpDefaultMin is the quiet default minimum for a pump.
	PumpDefaultMin = 35

	maxPlausibleRPM = 25000

	// Fans behind a slow controller (e.g. Dell's) ignore a new duty for many
	// seconds and then ramp; reading early would record the previous speed.
	settleDefault = 2500 * time.Millisecond
	settleFirst   = 15 * time.Second
	latencyProbe  = 30 // seconds watched for the first reaction
	measureReads  = 60
	maxRechecks   = 4
	stallMargin   = 5 // above the lowest duty a stalling pump turned at
)

// ErrNoTachometer means the header never reported a rotation.
var ErrNoTachometer = errors.New("no tachometer signal: nothing connected or header without RPM")

// Point is one measured duty.
type Point struct {
	PWM int `json:"pwm"`
	RPM int `json:"rpm"`
}

// Result is everything measured on one channel. Duties are raw percentages.
type Result struct {
	Kind     string `json:"kind"`
	CanStop  bool   `json:"can_stop"`
	StopPWM  int    `json:"stop_pwm"`  // lowest duty that keeps it spinning; 0 if it never stops
	StartPWM int    `json:"start_pwm"` // lowest duty that starts it from rest; 0 if it never stops
	// StallPWM is set when a pump or CPU fan stood still at a duty it should
	// bear; StopPWM is then the lowest one it was seen turning at.
	StallPWM int `json:"stall_pwm,omitempty"`
	MinRPM   int `json:"min_rpm"`
	StartRPM int `json:"start_rpm"`
	MaxRPM   int `json:"max_rpm"`
	EffMin   int `json:"eff_min_pwm"` // below this the speed no longer drops
	EffMax   int `json:"eff_max_pwm"` // above this the speed no longer rises
	// Controllable is false when the speed does not follow the duty.
	Controllable bool `json:"controllable"`
	// Levels is set when the fan only has a few fixed speeds (e.g. Dell SMM).
	Levels    int     `json:"levels,omitempty"`
	NoisyTach bool    `json:"noisy_tach"`
	ErrorPct  float64 `json:"error_pct"` // self-test: worst deviation on duties re-measured at the end
	Table     []Point `json:"table"`
}

// Fan is the hardware under test.
type Fan struct {
	Set  func(duty int) error
	Read func() int
	// Sleep waits or returns early when ctx is cancelled.
	Sleep func(ctx context.Context, d time.Duration)
	// Progress reports the current step; may be nil.
	Progress func(phase string, pct, duty, rpm int)
}

type run struct {
	ctx    context.Context
	fan    Fan
	result *Result
	pct    int
	settle time.Duration // wait before a new duty is measured
}

func (r *run) set(duty int) error {
	if err := r.ctx.Err(); err != nil {
		return context.Cause(r.ctx)
	}
	if NeverStops(r.result.Kind) && duty < PumpFloor {
		duty = PumpFloor
	}
	return r.fan.Set(duty)
}

func (r *run) report(phase string, duty, rpm int) {
	if r.fan.Progress != nil {
		r.fan.Progress(phase, r.pct, duty, rpm)
	}
}

func (r *run) wait(d time.Duration) error {
	r.fan.Sleep(r.ctx, d)
	if r.ctx.Err() != nil {
		return context.Cause(r.ctx)
	}
	return nil
}

// Filter removes tachometer glitches, which always read far too high, and
// returns the median of what is left.
func Filter(samples []int) (rpm int, kept []int) {
	var sane []int
	zeros := 0
	for _, s := range samples {
		switch {
		case s == 0:
			zeros++
		case s > 0 && s <= maxPlausibleRPM:
			sane = append(sane, s)
		}
	}
	if zeros > len(sane) || len(sane) == 0 {
		return 0, make([]int, zeros)
	}
	sort.Ints(sane)
	low := sane[0]
	for _, s := range sane {
		if s <= low+low*6/10 {
			kept = append(kept, s)
		}
	}
	return kept[len(kept)/2], kept
}

// measure drives a duty and waits until the speed stops changing.
func (r *run) measure(phase string, duty int) (int, error) {
	if err := r.set(duty); err != nil {
		return 0, err
	}
	if err := r.wait(r.settle); err != nil {
		return 0, err
	}
	var window []int
	rpm := 0
	for i := 0; i < measureReads; i++ {
		s := r.fan.Read()
		if s > maxPlausibleRPM {
			r.result.NoisyTach = true
		}
		window = append(window, s)
		if len(window) > 5 {
			window = window[1:]
		}
		var kept []int
		rpm, kept = Filter(window)
		r.report(phase, duty, rpm)
		if len(window) == 5 && len(kept) >= 4 {
			lo, hi := kept[0], kept[len(kept)-1]
			if hi-lo <= max(40, rpm/30) {
				return rpm, nil
			}
		}
		if err := r.wait(time.Second); err != nil {
			return 0, err
		}
	}
	r.result.NoisyTach = true
	return rpm, nil
}

// learnLatency lowers the duty from full speed and times the first reaction.
func (r *run) learnLatency(top int) error {
	duty := 25
	if NeverStops(r.result.Kind) {
		duty = PumpFloor
	}
	if err := r.set(duty); err != nil {
		return err
	}
	for i := 1; i <= latencyProbe; i++ {
		if err := r.wait(time.Second); err != nil {
			return err
		}
		s := r.fan.Read()
		r.report("latency", duty, s)
		if s <= maxPlausibleRPM && top-s > max(60, top/12) {
			if i > 3 {
				r.settle = time.Duration(i+3) * time.Second
			}
			return nil
		}
	}
	return nil
}

// recheck measures again the points that contradict the rest (a fan does not
// turn slower with more power). The worst one goes first and only a few are
// tried: one wrong fast reading must not send the whole table back to be read.
func (r *run) recheck(table map[int]int) error {
	slower := func(a, b int) bool { return a < b-max(60, b*3/20) }
	for try := 0; try < maxRechecks; try++ {
		worst, against := 0, 0
		for d, rpm := range table {
			n := 0
			for e, other := range table {
				if (e < d && slower(rpm, other)) || (e > d && slower(other, rpm)) {
					n++
				}
			}
			if n > against || (n == against && n > 0 && d > worst) {
				worst, against = d, n
			}
		}
		if against == 0 {
			return nil
		}
		// Come from the other end, so a slow reaction shows as a change.
		from := 100
		if worst > 60 {
			from = 30
		}
		if _, err := r.measure("recheck", from); err != nil {
			return err
		}
		rpm, err := r.measure("recheck", worst)
		if err != nil {
			return err
		}
		table[worst] = rpm
	}
	return nil
}

// stopFan waits for the rotor to be at rest.
func (r *run) stopFan() (bool, error) {
	if err := r.set(0); err != nil {
		return false, err
	}
	zeros := 0
	for i := 0; i < 30+int(r.settle/time.Second); i++ {
		if err := r.wait(time.Second); err != nil {
			return false, err
		}
		if r.fan.Read() == 0 {
			zeros++
			if zeros >= 3 {
				return true, nil
			}
		} else {
			zeros = 0
		}
	}
	return false, nil
}

// startsAt tells whether the fan leaves rest at this duty.
func (r *run) startsAt(duty int) (bool, int, error) {
	if ok, err := r.stopFan(); err != nil || !ok {
		return false, 0, err
	}
	if err := r.set(duty); err != nil {
		return false, 0, err
	}
	spinning := 0
	for i := 0; i < 10+int(r.settle/time.Second); i++ {
		if err := r.wait(time.Second); err != nil {
			return false, 0, err
		}
		s := r.fan.Read()
		r.report("start", duty, s)
		if s > 0 && s <= maxPlausibleRPM {
			spinning++
			if spinning >= 3 {
				return true, s, nil
			}
		} else {
			spinning = 0
		}
	}
	return false, 0, nil
}

// Run calibrates one channel. A pump is never taken below PumpFloor and its
// stop and start points are not probed.
func Run(ctx context.Context, fan Fan, kind string) (Result, error) {
	if !NeverStops(kind) {
		kind = KindFan
	}
	res := Result{Kind: kind, EffMax: 100}
	r := &run{ctx: ctx, fan: fan, result: &res, settle: settleFirst}
	table := map[int]int{}

	// 1. Full speed: is there a tachometer at all?
	r.pct = 5
	top, err := r.measure("max", 100)
	if err != nil {
		return res, err
	}
	if top == 0 {
		return res, ErrNoTachometer
	}
	table[100] = top
	r.settle = settleDefault
	if err := r.learnLatency(top); err != nil {
		return res, err
	}
	// The first reading may have been taken while still speeding up.
	if top, err = r.measure("max", 100); err != nil {
		return res, err
	}
	table[100] = max(top, table[100])

	// 2. Coarse sweep down.
	duties := []int{90, 80, 70, 60, 50, 40, 35, 30, 25, 20, 15, 10, 5, 0}
	lowestSpinning, highestStopped := 100, -1
	for i, d := range duties {
		if NeverStops(kind) && d < PumpFloor {
			break
		}
		r.pct = 8 + i*3
		rpm, err := r.measure("sweep", d)
		if err != nil {
			return res, err
		}
		table[d] = rpm
		if rpm == 0 && NeverStops(kind) {
			// Stop lowering at once and start it again.
			res.StallPWM, res.StopPWM = d, lowestSpinning
			if _, err := r.measure("restart", 100); err != nil {
				return res, err
			}
			break
		}
		if rpm == 0 {
			highestStopped = d
			break
		}
		lowestSpinning = d
	}
	res.CanStop = highestStopped >= 0

	// 3. Exact stop point, 1 % at a time.
	if res.CanStop {
		r.pct = 55
		stop := lowestSpinning
		// Spin it up again: stopping is measured from a turning rotor.
		if _, err := r.measure("stop", 60); err != nil {
			return res, err
		}
		if _, err := r.measure("stop", lowestSpinning); err != nil {
			return res, err
		}
		for d := lowestSpinning - 1; d > highestStopped; d-- {
			rpm, err := r.measure("stop", d)
			if err != nil {
				return res, err
			}
			table[d] = rpm
			if rpm == 0 {
				break
			}
			stop = d
		}
		res.StopPWM = stop

		// 4. Exact start point from rest.
		r.pct = 65
		start, startRPM := -1, 0
		for d := max(stop, 1); d <= 100 && start < 0; d += 3 {
			ok, rpm, err := r.startsAt(d)
			if err != nil {
				return res, err
			}
			if !ok {
				continue
			}
			start, startRPM = d, rpm
			for e := max(stop, d-2); e < d; e++ {
				ok, rpm, err := r.startsAt(e)
				if err != nil {
					return res, err
				}
				if ok {
					start, startRPM = e, rpm
					break
				}
			}
		}
		if start < 0 {
			start = 100
		}
		// Confirm it starts every time, not just once.
		for start < 100 {
			ok, rpm, err := r.startsAt(start)
			if err != nil {
				return res, err
			}
			if ok {
				startRPM = rpm
				break
			}
			start++
		}
		res.StartPWM, res.StartRPM = start, startRPM
	}

	r.pct = 76
	if err := r.recheck(table); err != nil {
		return res, err
	}

	// 5. Where the speed saturates, 1 % at a time.
	r.pct = 80
	res.MaxRPM = 0
	res.Table = clean(table, &res.NoisyTach)
	for _, p := range res.Table {
		res.MaxRPM = max(res.MaxRPM, p.RPM)
	}
	full := res.MaxRPM * 97 / 100
	coarseMax, below := 100, 0
	for _, p := range res.Table {
		if p.RPM >= full {
			coarseMax = p.PWM
			break
		}
		below = p.PWM
	}
	res.EffMax = coarseMax
	for d := coarseMax - 2; d > below; d -= 2 {
		rpm, err := r.measure("saturation", d)
		if err != nil {
			return res, err
		}
		table[d] = rpm
		if rpm < full {
			break
		}
		res.EffMax = d
	}
	if err := r.recheck(table); err != nil {
		return res, err
	}
	res.Table = clean(table, &res.NoisyTach)

	// 6. Floor of a fan that never stops.
	for _, p := range res.Table {
		if p.RPM > 0 {
			res.MinRPM = p.RPM
			break
		}
	}
	if !res.CanStop && kind == KindFan {
		limit := res.MinRPM + max(60, res.MinRPM/20)
		for _, p := range res.Table {
			if p.RPM > limit {
				break
			}
			res.EffMin = p.PWM
		}
	}
	res.Controllable = res.MaxRPM-res.MinRPM > res.MaxRPM/10 || res.CanStop
	if n := levels(res.Table); n >= 2 && n <= 4 {
		// Stepped hardware: rescaling the range would only skip the slow steps.
		res.Levels, res.EffMin, res.EffMax = n, 0, 100
	}

	// 7. Self-test on duties that were not used to build the table.
	for i, d := range []int{75, 45} {
		// Between two steps of a stepped fan there is nothing to predict.
		if _, measured := table[d]; measured || res.Levels > 0 || (res.CanStop && d <= res.StopPWM) {
			continue
		}
		r.pct = 90 + i*4
		want := Interpolate(res.Table, d)
		got, err := r.measure("verify", d)
		if err != nil {
			return res, err
		}
		if want > 0 {
			res.ErrorPct = math.Max(res.ErrorPct, math.Abs(float64(got-want))*100/float64(want))
		}
		table[d] = got
	}
	// Below the stop point the fan stands still by definition. A reading taken
	// there while it was still coasting would draw a curve that goes down.
	if res.CanStop {
		for d := range table {
			if d < res.StopPWM {
				table[d] = 0
			}
		}
	}
	res.Table = clean(table, &res.NoisyTach)
	res.ErrorPct = math.Round(res.ErrorPct*10) / 10
	r.pct = 100
	r.report("done", 100, res.MaxRPM)
	return res, nil
}

// levels counts the clearly different speeds in a table with enough points.
func levels(table []Point) int {
	var speeds []int
	for _, p := range table {
		if p.RPM > 0 {
			speeds = append(speeds, p.RPM)
		}
	}
	if len(speeds) < 8 {
		return 0
	}
	sort.Ints(speeds)
	// Compare with the first speed of each step, or a smooth ramp would chain into one.
	n, first := 1, speeds[0]
	for _, s := range speeds[1:] {
		if s-first > max(80, first/12) {
			n, first = n+1, s
		}
	}
	return n
}

// clean sorts the table and drops speeds no neighbour can explain.
func clean(table map[int]int, noisy *bool) []Point {
	out := make([]Point, 0, len(table))
	for d, rpm := range table {
		out = append(out, Point{PWM: d, RPM: rpm})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PWM < out[j].PWM })
	kept := out[:0]
	for i, p := range out {
		higher := 0 // the fastest of the next points
		for _, n := range out[i+1 : min(i+4, len(out))] {
			higher = max(higher, n.RPM)
		}
		prev := 0
		if len(kept) > 0 {
			prev = kept[len(kept)-1].RPM
		}
		isolated := higher > 0 && p.RPM > higher*2+500
		top := i == len(out)-1 && prev > 0 && p.RPM > prev*3+500
		if isolated || top {
			*noisy = true
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// Interpolate returns the expected speed at a duty from a sorted table.
func Interpolate(table []Point, duty int) int {
	if len(table) == 0 {
		return 0
	}
	if duty <= table[0].PWM {
		return table[0].RPM
	}
	for i := 1; i < len(table); i++ {
		if a, b := table[i-1], table[i]; duty <= b.PWM {
			return a.RPM + (b.RPM-a.RPM)*(duty-a.PWM)/(b.PWM-a.PWM)
		}
	}
	return table[len(table)-1].RPM
}

// Summary is a one line human description of a result.
func (r Result) Summary() string {
	s := fmt.Sprintf("%d-%d RPM", r.MinRPM, r.MaxRPM)
	if r.StallPWM > 0 {
		s += fmt.Sprintf(", stalls at %d%%: kept at %d%% or more", r.StallPWM, r.StopPWM+stallMargin)
	}
	switch {
	case !r.Controllable:
		s += ", speed does not follow PWM"
	case r.Kind == KindCPU:
		s += fmt.Sprintf(", CPU cooler (never below %d%%)", PumpFloor)
	case r.Kind == KindPump:
		s += fmt.Sprintf(", pump (never below %d%%)", PumpFloor)
	case r.CanStop:
		s += fmt.Sprintf(", stops below %d%%, starts at %d%%", r.StopPWM, r.StartPWM)
	default:
		s += ", never stops"
	}
	if r.Levels > 0 {
		s += fmt.Sprintf(", %d fixed speeds", r.Levels)
	}
	if r.NoisyTach {
		s += ", noisy tachometer"
	}
	return s
}

// NeverStops reports whether a kind of fan must always keep turning.
func NeverStops(kind string) bool { return kind == KindPump || kind == KindCPU }

// SafeMinimum is the lowest duty a pump or CPU fan that stalled should get.
func (r Result) SafeMinimum() int {
	if r.StallPWM == 0 {
		return 0
	}
	return min(100, r.StopPWM+stallMargin)
}
