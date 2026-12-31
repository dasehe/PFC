// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"
	"math"
	"slices"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/sessions"
)

// Taste is how the user wants a game cooled, asked in three plain questions.
type Taste struct {
	Noise    string `json:"noise"`    // "quiet", "normal" or "any"
	Cooling  string `json:"cooling"`  // "cool", "normal" or "warm"
	Reaction string `json:"reaction"` // "calm", "normal" or "instant"
}

// Suggestion is the answers a recording points to, and why.
type Suggestion struct {
	Taste
	Reasons []string `json:"reasons"`
	Minutes int      `json:"minutes"`
	// Learned: PFC tried fan speeds and knows what they are worth here.
	Learned bool `json:"learned"`
}

var (
	noiseGoal = map[string]string{"quiet": "quiet", "normal": "balanced", "any": "performance"}
	// The temperature a full response is built around.
	coolingTarget = map[string]float64{"cool": 70, "normal": 76, "warm": 82}
	reactions     = map[string]struct{ response, hysteresis, up, down float64 }{
		"calm":    {response: 20, hysteresis: 4, up: 5, down: 2},
		"normal":  {response: 8, hysteresis: 3, up: 15, down: 2},
		"instant": {response: 2, hysteresis: 2, up: 40, down: 3},
	}
)

func (t Taste) valid() error {
	if noiseGoal[t.Noise] == "" || coolingTarget[t.Cooling] == 0 || reactions[t.Reaction].up == 0 {
		return fmt.Errorf("%w: answer noise, cooling and reaction", config.ErrInvalid)
	}
	return nil
}

// SuggestTaste reads in the recordings how fast and how far this load heats up.
func SuggestTaste(recordings []sessions.Session) Suggestion {
	out := Suggestion{Taste: Taste{Noise: "normal", Cooling: "normal", Reaction: "normal"}, Reasons: []string{}}
	var hot, rises []float64
	seconds := int64(0)
	for _, s := range recordings {
		seconds += s.End - s.Start
		for i, x := range s.Samples {
			v, ok := x.Temps[sessions.Hottest]
			if !ok {
				continue
			}
			hot = append(hot, v)
			// How much it climbs in the next ten seconds.
			rise := 0.0
			for j := i + 1; j < len(s.Samples) && s.Samples[j].T-x.T <= 10; j++ {
				rise = max(rise, s.Samples[j].Temps[sessions.Hottest]-v)
			}
			rises = append(rises, rise)
		}
	}
	out.Minutes = int(seconds / 60)
	for _, p := range sessions.Propose(recordings) {
		out.Learned = out.Learned || p.PredictedC > 0
	}
	if len(hot) < 60 {
		return out
	}
	slices.Sort(hot)
	slices.Sort(rises)
	at := func(v []float64, p float64) float64 { return v[int(math.Round(p*float64(len(v)-1)))] }
	switch jump := at(rises, .98); {
	case jump >= 10:
		out.Reaction = "instant"
		out.Reasons = append(out.Reasons, fmt.Sprintf("The temperature jumps up to %.0f °C in ten seconds, so a quick reaction is suggested.", jump))
	case jump <= 4:
		out.Reaction = "calm"
		out.Reasons = append(out.Reasons, fmt.Sprintf("The temperature moves slowly (%.0f °C in ten seconds at most), so the fans can stay calm.", jump))
	}
	switch high := at(hot, .9); {
	case high >= 82:
		out.Cooling = "cool"
		out.Reasons = append(out.Reasons, fmt.Sprintf("It spends a good while at %.0f °C or more, so more cooling is suggested.", high))
	case high <= 62:
		out.Noise = "quiet"
		out.Reasons = append(out.Reasons, fmt.Sprintf("It stays cool (%.0f °C nearly all the time), so there is room to be quiet.", high))
	default:
		out.Reasons = append(out.Reasons, fmt.Sprintf("Nine tenths of the time it is at %.0f °C or less.", high))
	}
	return out
}

// Option is one way of cooling what was recorded, and what it would have done.
type Option struct {
	Key         string      `json:"key"`
	Recommended bool        `json:"recommended,omitempty"`
	Plan        ProfilePlan `json:"plan"`
	// Power of the fans (pumps apart) had they followed it through the
	// recordings, on average and at most.
	AvgPct  int `json:"avg_pct"`
	PeakPct int `json:"peak_pct"`
	// PredictedC is set only when PFC has tried speeds on this load.
	PredictedC float64 `json:"predicted_c,omitempty"`
}

// The three fixed options are answers too, so that all four compare.
var fixedTastes = map[string]Taste{
	"quiet":       {Noise: "quiet", Cooling: "warm", Reaction: "calm"},
	"balanced":    {Noise: "normal", Cooling: "normal", Reaction: "normal"},
	"performance": {Noise: "any", Cooling: "cool", Reaction: "instant"},
}

// Preview sets side by side three fixed options and the user's own answers.
type Preview struct {
	Suggestion Suggestion `json:"suggestion"`
	Answers    Taste      `json:"answers"`
	Options    []Option   `json:"options"`
}

// PreviewProfiles replays each option over the recordings. Without answers it
// uses the ones the recordings suggest.
func (e *Engine) PreviewProfiles(name string, recordings []sessions.Session, asked *Taste) (Preview, error) {
	out := Preview{Suggestion: SuggestTaste(recordings), Options: []Option{}}
	out.Answers = out.Suggestion.Taste
	if asked != nil {
		out.Answers = *asked
	}
	for _, key := range []string{"yours", "quiet", "balanced", "performance"} {
		taste, fixed := fixedTastes[key]
		if !fixed {
			taste = out.Answers
		}
		plan, err := e.PlanProfile(name, "", recordings, taste)
		if err != nil {
			return out, err
		}
		o := Option{Key: key, Recommended: key == "yours", Plan: plan}
		var sum float64
		var count, peak int
		for _, g := range plan.Groups {
			if g.Curve == nil {
				continue // a fixed speed is the pump's
			}
			for _, s := range recordings {
				for _, pct := range Replay(*g.Curve, s.Samples) {
					sum += float64(pct * len(g.Fans))
					count += len(g.Fans)
					peak = max(peak, pct)
				}
			}
		}
		if count > 0 {
			o.AvgPct, o.PeakPct = int(math.Round(sum/float64(count))), peak
			if c, ok := sessions.Predict(recordings, sum/float64(count)); ok {
				o.PredictedC = c
			}
		}
		out.Options = append(out.Options, o)
	}
	return out, nil
}
