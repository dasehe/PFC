// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"math"

	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
)

// Case pressure. A little more air in than out (positive pressure) keeps dust
// to the filtered intakes; more out than in draws it through every gap. There
// is no pressure sensor: the air is estimated from the speeds, taking every fan
// for alike, and those on a radiator as moving less.

const (
	radiatorFlow   = 0.6 // share of its free air a fan moves through a radiator
	neutralFlow    = 0.95
	defaultIntake  = 70 // most power an intake fan is raised to
	airflowIntake  = "intake"
	airflowExhaust = "exhaust"
)

// Airflow is the estimated balance of the case.
type Airflow struct {
	In  int `json:"in"` // revolutions per minute, summed over the fans
	Out int `json:"out"`
	// Balance is "positive", "neutral" or "negative".
	Balance string `json:"balance"`
	// Short: the intakes cannot make up for the exhaust within their limit.
	Short bool `json:"short,omitempty"`
}

// airWeight is how much air one revolution of this header moves, and which way.
func airWeight(f config.FanConfig) (float64, string) {
	n := float64(max(1, f.FanCount))
	if f.Radiator {
		n *= radiatorFlow
	}
	if f.Airflow == airflowIntake || f.Airflow == airflowExhaust {
		return n, f.Airflow
	}
	return 0, ""
}

func balanceOf(in, out float64) string {
	switch {
	case in >= out*1.02:
		return "positive"
	case in >= out*neutralFlow:
		return "neutral"
	}
	return "negative"
}

// airflowOf estimates the balance from what the fans are doing, nil when no
// fan says which way it blows.
func airflowOf(fans []config.FanConfig, rpm map[string]int) *Airflow {
	in, out, marked := 0.0, 0.0, false
	for _, f := range fans {
		w, way := airWeight(f)
		if way == "" || !f.Enabled {
			continue
		}
		marked = true
		if way == airflowIntake {
			in += w * float64(rpm[f.ID])
		} else {
			out += w * float64(rpm[f.ID])
		}
	}
	if !marked {
		return nil
	}
	return &Airflow{In: int(math.Round(in)), Out: int(math.Round(out)), Balance: balanceOf(in, out)}
}

// An airflow goal is how much air should come in for what goes out, and how
// little the chassis fans may turn.
type airflowGoal struct {
	ratio   float64 // intake over exhaust aimed at
	minimum int     // duty of chassis fans, so air keeps crossing the case
}

var airflowGoals = map[string]airflowGoal{
	"dust":     {ratio: 1.1},
	"balanced": {ratio: 1.0},
	"cooling":  {ratio: 1.0, minimum: 45},
}

// intakeFloor is the duty every measured intake fan needs at least for the
// intakes to move ratio times what the exhaust removes, up to limit. short
// reports it is not enough.
func intakeFloor(fans []config.FanConfig, rpm map[string]int, ratio float64, limit int) (duty int, short bool) {
	if limit <= 0 {
		limit = defaultIntake
	}
	flow := airflowOf(fans, rpm)
	if flow == nil || flow.Out == 0 {
		return 0, false
	}
	need := float64(flow.Out) * ratio
	for d := 0; d <= limit; d++ {
		if intakeAt(fans, d) >= need {
			return d, false
		}
	}
	return limit, true
}

// intakeAt is the air the measured intake fans move at one duty.
func intakeAt(fans []config.FanConfig, duty int) float64 {
	got := 0.0
	for _, f := range fans {
		if w, way := airWeight(f); way == airflowIntake && f.Enabled {
			got += w * float64(calib.Interpolate(f.RPMTable, duty))
		}
	}
	return got
}

// chassisFan is one that only moves air through the case.
func chassisFan(f config.FanConfig) bool {
	return !f.Radiator && f.Kind != calib.KindPump && f.Kind != calib.KindCPU && (f.Airflow == airflowIntake || f.Airflow == airflowExhaust)
}

// AirflowOption is what one goal would do with the fans as they turn now.
type AirflowOption struct {
	Goal    string `json:"goal"`
	In      int    `json:"in"`
	Out     int    `json:"out"`
	Balance string `json:"balance"`
	// IntakePct is the power of the intake fans; Short that even the limit is
	// not enough.
	IntakePct int  `json:"intake_pct"`
	Short     bool `json:"short,omitempty"`
}

// AirflowOptions simulates each goal from the present state, so the choice can
// be made knowing its effect and its noise.
func (e *Engine) AirflowOptions() []AirflowOption {
	e.mu.RLock()
	defer e.mu.RUnlock()
	now, duty := map[string]int{}, map[string]int{}
	for _, f := range e.lastStatus.Fans {
		now[f.ID], duty[f.ID] = f.RPM, f.TargetPWM
	}
	if airflowOf(e.cfg.Fans, now) == nil {
		return []AirflowOption{}
	}
	intake := 0
	for _, f := range e.cfg.Fans {
		if f.Airflow == airflowIntake && f.Enabled {
			intake = max(intake, duty[f.ID])
		}
	}
	var out []AirflowOption
	for _, name := range []string{"", "dust", "balanced", "cooling"} {
		speeds := map[string]int{}
		for k, v := range now {
			speeds[k] = v
		}
		o := AirflowOption{Goal: name, IntakePct: intake}
		if g, ok := airflowGoals[name]; ok {
			for _, f := range e.cfg.Fans {
				if f.Enabled && chassisFan(f) && duty[f.ID] < g.minimum && len(f.RPMTable) > 0 {
					speeds[f.ID] = max(speeds[f.ID], calib.Interpolate(f.RPMTable, g.minimum))
				}
			}
			floor, short := intakeFloor(e.cfg.Fans, speeds, g.ratio, e.cfg.IntakeLimit)
			o.IntakePct, o.Short = max(intake, floor, g.minimum), short
			for _, f := range e.cfg.Fans {
				if f.Airflow == airflowIntake && f.Enabled && len(f.RPMTable) > 0 {
					speeds[f.ID] = max(speeds[f.ID], calib.Interpolate(f.RPMTable, o.IntakePct))
				}
			}
		}
		a := airflowOf(e.cfg.Fans, speeds)
		o.In, o.Out, o.Balance = a.In, a.Out, a.Balance
		out = append(out, o)
	}
	return out
}
