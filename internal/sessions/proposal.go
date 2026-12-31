// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package sessions

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Goals are what the user can ask a game's cooling for, with the temperature
// each one aims to hold under load.
var Goals = map[string]float64{"quiet": 80, "balanced": 72, "performance": 65}

const (
	window    = 60   // seconds averaged into one reading of the machine
	minSpread = 20.0 // fan power must have varied this much to learn from it
)

// Proposal is the curve suggested for a goal.
type Proposal struct {
	Goal    string  `json:"goal"`
	TargetC float64 `json:"target_c"`
	Points  []Point `json:"points"`
	// PowerPct is the fan power expected under this load.
	PowerPct int `json:"power_pct"`
	// PredictedC is the temperature expected at that power; 0 when the
	// recordings cannot tell.
	PredictedC float64 `json:"predicted_c,omitempty"`
	Note       string  `json:"note"`
}

type reading struct{ power, temp, load float64 } // load -1: unknown

// movedPower averages the fans cooling can actually steer.
func movedPower(x Sample) (float64, bool) {
	sum, n := 0, 0
	for _, f := range x.Fans {
		if !f.Fixed {
			sum, n = sum+f.Pct, n+1
		}
	}
	if n == 0 {
		return 0, false
	}
	return float64(sum) / float64(n), true
}

// busyLoad is how hard the processor or a card must work for a minute to say
// something about the fans under load.
const busyLoad = 40.0

// busiest is the highest load of the processor or any card at a moment.
func busiest(x Sample) (float64, bool) {
	top, ok := 0.0, false
	for name, v := range x.Load {
		if name == "CPU" || strings.HasPrefix(name, "GPU ") {
			top, ok = max(top, v), true
		}
	}
	return top, ok
}

// readings are one minute averages of fan power and hottest temperature,
// leaving out the minute after the fans changed speed (still settling).
func readings(s Session) []reading {
	var all []reading
	var temp, power, load float64
	loaded := 0
	var n int
	var from int64
	flush := func() {
		if n >= window/int(step.Seconds())/2 {
			r := reading{power / float64(n), temp / float64(n), -1}
			if loaded > 0 {
				r.load = load / float64(loaded)
			}
			all = append(all, r)
		}
		temp, power, n, load, loaded = 0, 0, 0, 0, 0
	}
	for _, x := range s.Samples {
		t, ok := x.Temps[Hottest]
		if !ok || len(x.Fans) == 0 {
			continue
		}
		if n == 0 {
			from = x.T
		}
		p, moved := movedPower(x)
		if !moved {
			continue
		}
		temp, power, n = temp+t, power+p, n+1
		if l, ok := busiest(x); ok {
			load, loaded = load+l, loaded+1
		}
		if x.T-from >= window-int64(step.Seconds()) {
			flush()
		}
	}
	flush()
	var settled []reading
	for i, r := range all {
		if i > 0 && math.Abs(r.power-all[i-1].power) <= 8 {
			settled = append(settled, r)
		}
	}
	return settled
}

// cooling is how the temperature under load answers to fan power.
type cooling struct {
	base, slope float64 // temperature = base + slope*power
	lowest      float64 // fan power range seen
	highest     float64
	ok          bool
	// noEffect: the power varied enough and the temperature did not follow.
	noEffect bool
	mean     float64 // temperature under load
}

func learn(recordings []Session, busyLevel float64) cooling {
	var busy []reading
	for _, s := range recordings {
		// Only speeds PFC chose itself: a curve speeds the fans up because it
		// got hot, which would read as more air making it hotter.
		if !s.Learn {
			continue
		}
		for _, r := range readings(s) {
			// Idle minutes say little about the fans under load. The level
			// is taken from the busy end: a recording may start mid game.
			// Known load says it outright; without it, the temperature does.
			if r.load >= busyLoad || (r.load < 0 && r.temp >= max(45, busyLevel-20)) {
				busy = append(busy, r)
			}
		}
	}
	if len(busy) < 4 {
		return cooling{}
	}
	var sx, sy, sxx, sxy float64
	c := cooling{lowest: busy[0].power, highest: busy[0].power}
	for _, r := range busy {
		sx, sy, sxx, sxy = sx+r.power, sy+r.temp, sxx+r.power*r.power, sxy+r.power*r.temp
		c.lowest, c.highest = min(c.lowest, r.power), max(c.highest, r.power)
	}
	n := float64(len(busy))
	c.mean = sy / n
	d := n*sxx - sx*sx
	if c.highest-c.lowest < minSpread || d == 0 {
		return c
	}
	c.slope = (n*sxy - sx*sy) / d
	c.base = (sy - c.slope*sx) / n
	c.ok = c.slope < -0.02 // more air must cool
	c.noEffect = !c.ok
	return c
}

// Propose makes a curve for each goal from the recordings, whatever behaviour
// or speeds they were made with.
func Propose(recordings []Session) []Proposal {
	var temps []float64
	var powers []float64
	for _, s := range recordings {
		for _, x := range s.Samples {
			if t, ok := x.Temps[Hottest]; ok {
				temps = append(temps, t)
			}
			if p, ok := movedPower(x); ok {
				powers = append(powers, p)
			}
		}
	}
	if len(temps) < 60 { // two minutes
		return nil
	}
	slices.Sort(temps)
	slices.Sort(powers)
	rest, busy := percentile(temps, .1), percentile(temps, .9)
	c := learn(recordings, busy)
	var out []Proposal
	for _, goal := range []string{"quiet", "balanced", "performance"} {
		p := Proposal{Goal: goal, TargetC: Goals[goal]}
		var power float64
		if c.ok {
			power = min(100, max(25, (p.TargetC-c.base)/c.slope))
			p.PredictedC = round1(c.base + c.slope*power)
			p.Note = fmt.Sprintf("Learnt from how this load answered to the fans: about %.1f °C less for every 10 %% more.", -10*c.slope)
			if c.slope > -0.1 {
				p.Note += " The fans barely change this temperature, so there is little to gain by running them harder."
			}
			if p.PredictedC > p.TargetC+2 {
				p.Note += " Even at full speed it stays above the goal."
			}
			if power < c.lowest-10 || power > c.highest+10 {
				p.Note += " That speed is outside what was tried, so take it as an estimate."
			}
		} else if c.noEffect {
			// Tried, and running the fans harder cooled nothing: keep them low.
			power = max(25, min(c.lowest, 40))
			p.PredictedC = round1(c.mean)
			p.Note = "The fans were tried at different speeds and made no measurable difference to this temperature (a card with its own fan, or a load that kept changing), so they are kept low."
			if c.mean > p.TargetC+2 {
				p.Note += " It stays above the goal: look at the cooling of whatever is hot."
			}
		} else {
			// Nothing to predict with: start from what was used and lean by goal.
			used := 50.0
			if len(powers) > 0 {
				used = percentile(powers, .75)
			}
			lean := (busy - p.TargetC) * 2.5
			power = min(100, max(30, used+lean))
			p.Note = "Temperatures cannot be predicted from this: the fans only followed their curve. Record with \"try fan speeds\" ticked for a measured answer."
			if busy < 55 {
				p.Note = "The machine was hardly loaded in this recording, so this is only a starting point. Record while it is working hard."
			}
		}
		p.PowerPct = int(math.Round(power))
		// Quiet at rest, the learnt power when the goal is reached, all out above it.
		top := p.TargetC
		a := min(math.Round(rest+3), top-18)
		b := min(max(math.Round((a+top)/2), a+6), top-6)
		low := 25
		mid := max(low+5, int(math.Round(float64(low)+float64(p.PowerPct-low)*.5)))
		high := max(mid+5, p.PowerPct)
		p.Points = []Point{{a, low}, {b, min(mid, 90)}, {top, min(high, 95)}, {top + 8, 100}}
		out = append(out, p)
	}
	return out
}

// Predict is the temperature these recordings point to with the fans at pct,
// only when PFC tried speeds in them.
func Predict(recordings []Session, pct float64) (float64, bool) {
	var temps []float64
	for _, s := range recordings {
		for _, x := range s.Samples {
			if t, ok := x.Temps[Hottest]; ok {
				temps = append(temps, t)
			}
		}
	}
	if len(temps) < 60 {
		return 0, false
	}
	slices.Sort(temps)
	c := learn(recordings, percentile(temps, .9))
	if !c.ok {
		return 0, false
	}
	return round1(c.base + c.slope*pct), true
}
