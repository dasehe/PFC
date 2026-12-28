// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package sessions

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Recordings with the same name (game or program) are judged together: what
// each behaviour did in them says which one suits it best.

// Key is how names are matched: "Forza " and "forza" are the same game.
func Key(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// Game summarises the recordings of one name.
type Game struct {
	Name     string `json:"name"`
	Sessions int    `json:"sessions"`
	Seconds  int64  `json:"seconds"`
}

// Games lists the recorded names, the most recorded first.
func (s *Store) Games() []Game {
	byKey := map[string]*Game{}
	out := []Game{}
	var order []string
	for _, x := range s.List() {
		if x.Active {
			continue
		}
		k := Key(x.Name)
		if byKey[k] == nil {
			byKey[k] = &Game{Name: x.Name}
			order = append(order, k)
		}
		byKey[k].Sessions++
		byKey[k].Seconds += x.End - x.Start
	}
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	slices.SortStableFunc(out, func(a, b Game) int { return b.Sessions - a.Sessions })
	return out
}

// Recordings returns every finished session of a name, with its samples.
func (s *Store) Recordings(name string) []Session {
	var out []Session
	for _, x := range s.List() {
		if !x.Active && Key(x.Name) == Key(name) {
			if full, err := s.Get(x.ID); err == nil {
				out = append(out, full)
			}
		}
	}
	return out
}

// Trial is what one behaviour achieved over the recordings it was used in.
type Trial struct {
	Behaviour string  `json:"behaviour"`
	Sessions  int     `json:"sessions"`
	Seconds   int64   `json:"seconds"`
	PeakC     float64 `json:"peak_c"`
	AbovePct  int     `json:"above_pct"` // time with any temperature over its target
	FanPct    int     `json:"fan_pct"`   // average power of all fans
	Within    bool    `json:"within"`
}

// GameReport is the verdict over all the recordings of a game.
type GameReport struct {
	Report
	Trials []Trial `json:"trials"`
}

func targetOf(name string, t Targets) float64 {
	switch {
	case strings.HasPrefix(name, "GPU"):
		return t.GPU
	case name == Hottest:
		return max(t.CPU, t.GPU)
	}
	return t.CPU
}

// Judge puts every recording of a game together.
func Judge(recordings []Session, t Targets) GameReport {
	all := Session{Behaviour: ""}
	var seconds int64
	swings := map[string]float64{}
	type sum struct {
		trial                Trial
		samples, above, fanN int
		fanSum               int
	}
	trials := map[string]*sum{}
	for _, x := range recordings {
		length := x.End - x.Start
		seconds += length
		all.Samples = append(all.Samples, x.Samples...)
		for _, f := range Analyse(x, t).Fans {
			swings[f.Name] += f.Swings * float64(length)
		}
		// Each moment counts for the behaviour in use then.
		counted := map[string]bool{}
		for i, p := range x.Samples {
			name := behaviourAt(x, p)
			tr := trials[name]
			if tr == nil {
				tr = &sum{trial: Trial{Behaviour: name}}
				trials[name] = tr
			}
			if !counted[name] {
				tr.trial.Sessions, counted[name] = tr.trial.Sessions+1, true
			}
			tr.samples++
			if i > 0 {
				tr.trial.Seconds += min(p.T-x.Samples[i-1].T, int64(2*step.Seconds()))
			}
			over := false
			for n, v := range p.Temps {
				over = over || v > targetOf(n, t)
				if n != Hottest {
					tr.trial.PeakC = max(tr.trial.PeakC, v)
				}
			}
			if over {
				tr.above++
			}
			for _, f := range p.Fans {
				tr.fanSum, tr.fanN = tr.fanSum+f.Pct, tr.fanN+1
			}
		}
	}
	all.End = seconds
	// One behaviour in every recording: the general advice can speak of it.
	if len(trials) == 1 {
		for name := range trials {
			all.Behaviour = name
		}
	}
	out := GameReport{Report: Analyse(all, t), Trials: []Trial{}}
	for i, f := range out.Fans {
		out.Fans[i].Swings = 0
		if seconds > 0 {
			out.Fans[i].Swings = round1(swings[f.Name] / float64(seconds))
		}
	}
	for _, tr := range trials {
		if tr.samples == 0 {
			continue
		}
		tr.trial.AbovePct = int(math.Round(100 * float64(tr.above) / float64(tr.samples)))
		if tr.fanN > 0 {
			tr.trial.FanPct = tr.fanSum / tr.fanN
		}
		tr.trial.Within = tr.trial.AbovePct <= 5 && tr.trial.PeakC < max(t.CPU, t.GPU)+5
		out.Trials = append(out.Trials, tr.trial)
	}
	slices.SortFunc(out.Trials, func(a, b Trial) int { return strings.Compare(a.Behaviour, b.Behaviour) })
	choose(&out, len(recordings), t)
	out.Proposals = Propose(recordings)
	return out
}

var titles = map[string]string{"quiet": "Quiet", "balanced": "Balanced", "performance": "Performance", "custom": "Custom", "": "BIOS"}

// choose names the behaviour that served the game best: the calmest one that
// kept within the targets, or else the one that came closest to them.
func choose(r *GameReport, recordings int, t Targets) {
	if r.Seconds < 120 || len(r.Trials) == 0 {
		return // Analyse already said it is too short
	}
	best := -1
	for i, x := range r.Trials {
		switch b := best; {
		case b < 0:
			best = i
		case x.Within != r.Trials[b].Within:
			if x.Within {
				best = i
			}
		case x.Within:
			if x.FanPct < r.Trials[b].FanPct {
				best = i
			}
		case x.AbovePct < r.Trials[b].AbovePct || (x.AbovePct == r.Trials[b].AbovePct && x.PeakC < r.Trials[b].PeakC):
			best = i
		}
	}
	w := r.Trials[best]
	advice := []string{fmt.Sprintf("Judged on %d recording(s), %d minutes in all.", recordings, r.Seconds/60)}
	switch {
	case len(r.Trials) == 1:
		advice = append(advice, r.Advice...)
		advice = append(advice, fmt.Sprintf("Only %s has been tried: record it with another behaviour too and they can be compared.", titles[w.Behaviour]))
	case w.Within:
		r.Behaviour = w.Behaviour
		advice = append(advice, fmt.Sprintf("Best for it so far: %s. It stayed within the targets (peak %.0f °C) with the fans at %d %% on average.", titles[w.Behaviour], w.PeakC, w.FanPct))
	default:
		r.Behaviour = w.Behaviour
		advice = append(advice, fmt.Sprintf("None kept within the targets. %s came closest (peak %.0f °C, %d %% of the time over).", titles[w.Behaviour], w.PeakC, w.AbovePct))
		switch {
		case !slices.ContainsFunc(r.Trials, func(x Trial) bool { return x.Behaviour == "performance" }):
			r.Behaviour = "performance"
			advice = append(advice, "Try Performance for this one.")
		case w.Behaviour != "performance":
			advice = append(advice, "Performance was tried and did no better: check airflow, dust and thermal paste.")
		}
	}
	if r.Behaviour == "" || r.Behaviour == "custom" && len(r.Trials) == 1 {
		r.Behaviour = ""
	}
	r.Advice = advice
}
