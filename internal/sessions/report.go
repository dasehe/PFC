// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package sessions

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// Hottest is the series a single cooling curve follows: processor or graphics
// card, whichever is higher.
const Hottest = "Hottest"

// Targets are the temperatures the user wants to stay under.
type Targets struct {
	CPU float64 `json:"cpu"`
	GPU float64 `json:"gpu"`
}

// TempStats describes one temperature over a session.
type TempStats struct {
	Name      string  `json:"name"`
	Avg       float64 `json:"avg"`
	Max       float64 `json:"max"`
	Target    float64 `json:"target"`
	AbovePct  int     `json:"above_pct"` // share of the time over the target
	RestLevel float64 `json:"low"`       // 10th percentile
	BusyLevel float64 `json:"high"`      // 90th percentile
}

// FanStats describes one fan over a session.
type FanStats struct {
	Name   string `json:"name"`
	AvgPct int    `json:"avg_pct"`
	MaxPct int    `json:"max_pct"`
	AvgRPM int    `json:"avg_rpm"`
	// Swings per ten minutes: how often it turned from speeding up to slowing
	// down, or back, by five points or more.
	Swings float64 `json:"swings"`
}

// Point is a suggested curve point.
type Point struct {
	TempC float64 `json:"temp_c"`
	PWM   int     `json:"pwm"`
}

// Report is what a session says about the cooling.
type Report struct {
	Seconds int64       `json:"seconds"`
	Temps   []TempStats `json:"temps"`
	Fans    []FanStats  `json:"fans"`
	// Behaviour is the one advised, empty to stay as it is.
	Behaviour string   `json:"behaviour"`
	Advice    []string `json:"advice"`
	// Curve is a curve fitted to this session, for the hottest temperature.
	Curve []Point `json:"curve,omitempty"`
	// Spots describes the hottest point of each graphics card.
	Spots []SpotStats `json:"spots,omitempty"`
	// Loads and Powers summarise how hard the machine worked.
	Loads  []UseStats `json:"loads,omitempty"`
	Powers []UseStats `json:"powers,omitempty"`
	// Proposals has the curve suggested for each goal.
	Proposals []Proposal `json:"proposals,omitempty"`
}

func percentile(sorted []float64, p float64) float64 {
	return sorted[int(math.Round(p*float64(len(sorted)-1)))]
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// Analyse judges a session against the targets.
func Analyse(s Session, t Targets) Report {
	r := Report{Seconds: s.End - s.Start, Temps: []TempStats{}, Fans: []FanStats{}, Advice: []string{}}
	temps, fans := map[string][]float64{}, map[string][]Fan{}
	for _, x := range s.Samples {
		for n, v := range x.Temps {
			temps[n] = append(temps[n], v)
		}
		for n, v := range x.Fans {
			fans[n] = append(fans[n], v)
		}
	}
	names := func(n int, each func(func(string))) []string {
		out := make([]string, 0, n)
		each(func(s string) { out = append(out, s) })
		sort.Strings(out)
		return out
	}
	for _, name := range names(len(temps), func(add func(string)) {
		for n := range temps {
			add(n)
		}
	}) {
		v := temps[name]
		target := t.CPU
		if strings.HasPrefix(name, "GPU") {
			target = t.GPU
		} else if name == Hottest {
			target = max(t.CPU, t.GPU)
		}
		sum, above := 0.0, 0
		for _, x := range v {
			sum += x
			if x > target {
				above++
			}
		}
		sorted := slices.Clone(v)
		slices.Sort(sorted)
		r.Temps = append(r.Temps, TempStats{Name: name, Avg: round1(sum / float64(len(v))), Max: round1(sorted[len(sorted)-1]), Target: target,
			AbovePct: int(math.Round(100 * float64(above) / float64(len(v)))), RestLevel: round1(percentile(sorted, .1)), BusyLevel: round1(percentile(sorted, .9))})
	}
	for _, name := range names(len(fans), func(add func(string)) {
		for n := range fans {
			add(n)
		}
	}) {
		v := fans[name]
		f := FanStats{Name: name}
		sumP, sumR, swings, dir, mark := 0, 0, 0, 0, v[0].Pct
		for _, x := range v {
			sumP, sumR = sumP+x.Pct, sumR+x.RPM
			f.MaxPct = max(f.MaxPct, x.Pct)
			// mark trails the extreme of the current direction.
			switch d := x.Pct - mark; {
			case d >= 5 && dir <= 0:
				if dir < 0 {
					swings++
				}
				dir, mark = 1, x.Pct
			case d <= -5 && dir >= 0:
				if dir > 0 {
					swings++
				}
				dir, mark = -1, x.Pct
			case (dir > 0 && d > 0) || (dir < 0 && d < 0):
				mark = x.Pct
			}
		}
		f.AvgPct, f.AvgRPM = sumP/len(v), sumR/len(v)
		// A rate from a few seconds means nothing, and while learning the
		// changes are PFC's own.
		if r.Seconds >= 120 && !s.Learn {
			f.Swings = round1(float64(swings) * 600 / float64(r.Seconds))
		}
		r.Fans = append(r.Fans, f)
	}
	advise(&r, s, t)
	r.Spots = spotStats(s.Samples)
	r.Loads = useStats(s.Samples, func(x Sample) map[string]float64 { return x.Load })
	r.Powers = useStats(s.Samples, func(x Sample) map[string]float64 { return x.Power })
	if used := behaviours(s); len(used) > 1 {
		r.Advice = append(r.Advice, "The behaviour changed during this recording ("+strings.Join(used, ", ")+"): each part is judged with its own.")
	}
	r.Proposals = Propose([]Session{s})
	return r
}

func advise(r *Report, s Session, t Targets) {
	say := func(format string, args ...any) { r.Advice = append(r.Advice, fmt.Sprintf(format, args...)) }
	if r.Seconds < 120 || len(s.Samples) < 30 {
		say("Too short to judge: record at least a few minutes of play or work.")
		return
	}
	var hot, warm []string
	cool := true
	var top *TempStats
	for i, x := range r.Temps {
		if x.Name == Hottest {
			top = &r.Temps[i]
			continue
		}
		switch {
		case x.Max >= x.Target+5 || x.AbovePct > 10:
			hot = append(hot, fmt.Sprintf("%s reached %.0f °C (%d %% of the time over %.0f °C)", x.Name, x.Max, x.AbovePct, x.Target))
		case x.Max > x.Target:
			warm = append(warm, fmt.Sprintf("%s touched %.0f °C", x.Name, x.Max))
		}
		if x.Max > x.Target-10 {
			cool = false
		}
	}
	highest, average, swinging := 0, 0, ""
	for _, f := range r.Fans {
		highest = max(highest, f.MaxPct)
		average = max(average, f.AvgPct)
		if f.Swings > 6 {
			swinging = f.Name
		}
	}
	quieter := map[string]string{"performance": "balanced", "balanced": "quiet", "custom": "quiet"}
	switch {
	case len(hot) > 0 && s.Behaviour == "performance" && highest >= 90:
		say("%s. The fans are already near their limit: check airflow, dust and the thermal paste.", strings.Join(hot, "; "))
	case len(hot) > 0:
		r.Behaviour = "performance"
		say("%s. More cooling is advised.", strings.Join(hot, "; "))
	case len(warm) > 0:
		say("%s, only briefly. The current setting is about right.", strings.Join(warm, "; "))
	case cool && average > 40 && quieter[s.Behaviour] != "":
		r.Behaviour = quieter[s.Behaviour]
		say("Everything stayed at least 10 °C under the targets with the fans averaging up to %d %%: it can be quieter.", average)
	default:
		say("Temperatures stayed within the targets: nothing needs changing.")
	}
	if swinging != "" {
		say("%s kept speeding up and slowing down. A longer response time or more hysteresis would calm it.", swinging)
	}
	if top == nil {
		return
	}
	// Quiet up to the level the load usually starts from, firmer towards the target.
	target := max(t.CPU, t.GPU)
	a := min(math.Round(top.RestLevel+3), target-22)
	b := min(max(math.Round((top.RestLevel+top.BusyLevel)/2), a+6), target-12)
	c := min(max(math.Round(top.BusyLevel), b+4), target-4)
	r.Curve = []Point{{a, 25}, {b, 40}, {c, 60}, {target + 3, 100}}
}

// Hotspot against the card's own temperature. A wide gap held for a while
// often means the cooler does not sit well: paste or pads.
const (
	spotGapHigh = 35.0 // degrees between hotspot and GPU temperature
	spotHigh    = 95.0
	spotLoaded  = 60.0 // below this hotspot the gap says nothing
)

// SpotStats is the hotspot of one card over a session.
type SpotStats struct {
	Name    string  `json:"name"`
	Max     float64 `json:"max"`
	Gap     float64 `json:"gap"` // typical (median) gap under load
	MaxGap  float64 `json:"max_gap"`
	Warning string  `json:"warning,omitempty"`
}

func spotStats(samples []Sample) []SpotStats {
	type acc struct {
		max        float64
		gaps       []float64
		wide, high int
	}
	cards := map[string]*acc{}
	for _, x := range samples {
		for name, spot := range x.Spots {
			edge, ok := x.Temps[name]
			if !ok || spot <= 0 {
				continue
			}
			c := cards[name]
			if c == nil {
				c = &acc{}
				cards[name] = c
			}
			c.max = max(c.max, spot)
			if spot >= spotHigh {
				c.high++
			}
			if spot >= spotLoaded {
				c.gaps = append(c.gaps, spot-edge)
				if spot-edge >= spotGapHigh {
					c.wide++
				}
			}
		}
	}
	var out []SpotStats
	for name, c := range cards {
		s := SpotStats{Name: name, Max: round1(c.max)}
		if len(c.gaps) > 0 {
			slices.Sort(c.gaps)
			s.Gap, s.MaxGap = round1(percentile(c.gaps, .5)), round1(c.gaps[len(c.gaps)-1])
		}
		var why []string
		// A few readings could be a passing peak: ask for some persistence.
		if c.wide >= 5 && c.wide*10 >= len(c.gaps) {
			why = append(why, fmt.Sprintf("the hotspot ran up to %.0f °C above the GPU temperature (15 to 25 is usual)", s.MaxGap))
		}
		if c.high >= 3 {
			why = append(why, fmt.Sprintf("the hotspot reached %.0f °C", s.Max))
		}
		if len(why) > 0 {
			s.Warning = fmt.Sprintf("Possible problem, worth checking on %s: %s. Look at the card's paste, pads and mounting, and its fans and dust.", name, strings.Join(why, " and "))
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b SpotStats) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// UseStats is the average and peak of one load or power reading.
type UseStats struct {
	Name string  `json:"name"`
	Avg  float64 `json:"avg"`
	Max  float64 `json:"max"`
}

func useStats(samples []Sample, of func(Sample) map[string]float64) []UseStats {
	sum, top, n := map[string]float64{}, map[string]float64{}, map[string]int{}
	for _, x := range samples {
		for k, v := range of(x) {
			sum[k], n[k], top[k] = sum[k]+v, n[k]+1, max(top[k], v)
		}
	}
	var out []UseStats
	for k := range sum {
		out = append(out, UseStats{Name: k, Avg: round1(sum[k] / float64(n[k])), Max: round1(top[k])})
	}
	slices.SortFunc(out, func(a, b UseStats) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// behaviours lists, in order of appearance, what was in use during x.
func behaviours(x Session) []string {
	var out []string
	for _, p := range x.Samples {
		name := titles[behaviourAt(x, p)]
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
