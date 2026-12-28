// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package sessions

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func record(t *testing.T, s *Store, behaviour string, temp func(int) float64, pct func(int) int) Session {
	t.Helper()
	t0 := time.Unix(1_700_000_000, 0)
	if _, err := s.Start(t0, "Game", behaviour, false); err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		v := temp(i)
		s.Add(t0.Add(time.Duration(i)*step), map[string]float64{"CPU": v - 10, "GPU vDSH": v, Hottest: v},
			map[string]Fan{"Rear": {Pct: pct(i), RPM: pct(i) * 20}}, []string{"vDSH"})
	}
	done, err := s.Stop()
	if err != nil {
		t.Fatal(err)
	}
	x, err := s.Get(done.ID)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestRecordingIsKeptAndRemoved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	s := Open(dir)
	x := record(t, s, "balanced", func(int) float64 { return 60 }, func(int) int { return 30 })
	if len(x.Samples) != 300 || x.Active || x.Machines[0] != "vDSH" || x.End-x.Start != 598 {
		t.Fatalf("%d samples, %+v", len(x.Samples), s.summary(x))
	}
	if l := Open(dir).List(); len(l) != 1 || l[0].Name != "Game" || l[0].Samples != nil {
		t.Fatalf("%+v", l)
	}
	for _, bad := range []string{"../x", "", "a"} {
		if _, err := s.Get(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	if err := s.Delete(x.ID); err != nil || len(s.List()) != 0 {
		t.Fatal("not deleted")
	}
	if n := len(Thin(make([]Sample, 5000))); n > maxReturn+1 || n < maxReturn/2 {
		t.Fatalf("thinned to %d", n)
	}
}

func TestAdvice(t *testing.T) {
	targets := Targets{CPU: 75, GPU: 75}
	for _, c := range []struct {
		behaviour string
		temp      float64
		pct       int
		want      string
	}{
		{"balanced", 84, 60, "performance"},
		{"performance", 55, 60, "balanced"},
		{"balanced", 70, 40, ""},
		{"performance", 90, 100, ""}, // already at the limit
	} {
		x := record(t, Open(filepath.Join(t.TempDir(), "s")), c.behaviour, func(int) float64 { return c.temp }, func(int) int { return c.pct })
		r := Analyse(x, targets)
		if r.Behaviour != c.want || len(r.Advice) == 0 {
			t.Fatalf("%+v: %q %v", c, r.Behaviour, r.Advice)
		}
		for i := 1; i < len(r.Curve); i++ {
			if r.Curve[i].TempC <= r.Curve[i-1].TempC || r.Curve[i].PWM <= r.Curve[i-1].PWM {
				t.Fatalf("curve %v", r.Curve)
			}
		}
	}
	// A fan going up and down every 20 s is reported.
	x := record(t, Open(filepath.Join(t.TempDir(), "s")), "balanced", func(int) float64 { return 60 },
		func(i int) int { return 30 + 20*((i/10)%2) })
	r := Analyse(x, targets)
	if r.Fans[0].Swings < 20 || len(r.Advice) < 2 {
		t.Fatalf("%+v %v", r.Fans, r.Advice)
	}
}

func TestAGameIsJudgedOnAllItsRecordings(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "s"))
	t0 := time.Unix(1_700_000_000, 0)
	play := func(i int, name, behaviour string, temp float64, pct int) {
		at := t0.Add(time.Duration(i) * time.Hour)
		if _, err := s.Start(at, name, behaviour, false); err != nil {
			t.Fatal(err)
		}
		for j := range 200 {
			s.Add(at.Add(time.Duration(j)*step), map[string]float64{"GPU vDSH": temp, Hottest: temp}, map[string]Fan{"Rear": {Pct: pct, RPM: 900}}, nil)
		}
		if _, err := s.Stop(); err != nil {
			t.Fatal(err)
		}
	}
	targets := Targets{CPU: 75, GPU: 75}
	play(1, "Forza", "quiet", 82, 35)
	play(2, "forza ", "balanced", 71, 50)
	play(3, "Forza", "performance", 64, 85)
	play(4, "Other", "quiet", 50, 20)
	if g := s.Games(); len(g) != 2 || g[0].Sessions != 3 || g[1].Name != "Other" {
		t.Fatalf("%+v", g)
	}
	r := Judge(s.Recordings("FORZA"), targets)
	if len(r.Trials) != 3 || r.Behaviour != "balanced" || r.Seconds < 1100 || len(r.Curve) != 4 {
		t.Fatalf("%q %+v %v", r.Behaviour, r.Trials, r.Advice)
	}
	// With a stricter target only the strongest one is enough.
	if r := Judge(s.Recordings("Forza"), Targets{CPU: 65, GPU: 65}); r.Behaviour != "performance" {
		t.Fatalf("%q %v", r.Behaviour, r.Advice)
	}
}

// A machine under a steady load where every 10 % of fan takes 3 degrees off.
func TestLearnsFromTheSpeedsTriedAndAimsAtTheGoal(t *testing.T) {
	x := Session{Name: "Game", Learn: true}
	at := int64(1_700_000_000)
	add := func(seconds int, temp float64, pct int) {
		for range seconds / 2 {
			x.Samples = append(x.Samples, Sample{T: at, Temps: map[string]float64{Hottest: temp}, Fans: map[string]Fan{"Rear": {Pct: pct}}})
			at += 2
		}
	}
	add(120, 40, 25) // at rest
	for _, pct := range []int{45, 80, 60, 95} {
		add(180, 92-0.3*float64(pct), pct)
	}
	got := map[string]Proposal{}
	for _, p := range Propose([]Session{x}) {
		got[p.Goal] = p
		for i := 1; i < len(p.Points); i++ {
			if p.Points[i].TempC <= p.Points[i-1].TempC || p.Points[i].PWM < p.Points[i-1].PWM {
				t.Fatalf("%s: %v", p.Goal, p.Points)
			}
		}
	}
	// 92 - 0.3p: 80 C needs 40 %, 72 C needs 67 %, 65 C needs 90 %.
	for goal, want := range map[string]int{"quiet": 40, "balanced": 67, "performance": 90} {
		if p := got[goal]; p.PowerPct < want-3 || p.PowerPct > want+3 || p.PredictedC == 0 {
			t.Fatalf("%s: %+v", goal, p)
		}
	}
	// Without variation nothing is predicted.
	y := Session{Learn: true, Samples: x.Samples[:200]}
	if p := Propose([]Session{y}); len(p) != 3 || p[0].PredictedC != 0 || p[0].PowerPct > p[2].PowerPct {
		t.Fatalf("%+v", p)
	}
}

func TestLearningStepsStartAfterAWarmUp(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "s"))
	t0 := time.Unix(1_700_000_000, 0)
	if _, err := s.Start(t0, "Game", "quiet", true); err != nil {
		t.Fatal(err)
	}
	if _, on := s.Learning(t0.Add(time.Minute)); on {
		t.Fatal("no warm up")
	}
	for i, want := range []int{45, 80, 60, 95, 45} {
		if got, on := s.Learning(t0.Add(learnWarmup + time.Duration(i)*learnStep + time.Second)); !on || got != want {
			t.Fatalf("step %d: %d %v", i, got, on)
		}
	}
}

// Recorded from the middle of a game: there is no idle part, and more air
// hardly helps.
func TestLearnsWhenTheRecordingStartsUnderLoad(t *testing.T) {
	x := Session{Name: "Game", Learn: true}
	at := int64(1_700_000_000)
	for _, step := range [][2]float64{{40, 62}, {45, 62}, {80, 59.6}, {60, 60.8}, {95, 58.7}} {
		for range 90 {
			x.Samples = append(x.Samples, Sample{T: at, Temps: map[string]float64{Hottest: step[1]}, Fans: map[string]Fan{"Rear": {Pct: int(step[0])}}})
			at += 2
		}
	}
	p := Propose([]Session{x})
	if len(p) != 3 || p[0].PredictedC == 0 || p[0].PowerPct != 25 || !strings.Contains(p[0].Note, "barely change") {
		t.Fatalf("%+v", p)
	}
}

func TestAWideHotspotIsReportedForChecking(t *testing.T) {
	session := func(edge, spot float64, n int) Session {
		x := Session{}
		for i := range 100 {
			s := Sample{T: int64(i * 2), Temps: map[string]float64{"GPU vDSH": 55}, Spots: map[string]float64{"GPU vDSH": 72}}
			if i < n {
				s.Temps["GPU vDSH"], s.Spots["GPU vDSH"] = edge, spot
			}
			x.Samples = append(x.Samples, s)
		}
		x.End = 200
		return x
	}
	for _, c := range []struct {
		edge, spot float64
		n          int
		warn       bool
	}{
		{51, 96, 40, true},  // seen on an RX 7600 XT
		{60, 98, 40, true},  // too hot even with a normal gap
		{51, 96, 2, false},  // a passing peak
		{65, 85, 90, false}, // usual
	} {
		s := Analyse(session(c.edge, c.spot, c.n), Targets{CPU: 72, GPU: 72}).Spots
		if len(s) != 1 || (s[0].Warning != "") != c.warn {
			t.Fatalf("%+v: %+v", c, s)
		}
	}
}

func TestPumpsDoNotDiluteWhatWasTried(t *testing.T) {
	x := Sample{Fans: map[string]Fan{"Rear": {Pct: 45}, "Pump": {Pct: 100, Fixed: true}}}
	if p, ok := movedPower(x); !ok || p != 45 {
		t.Fatalf("%v %v", p, ok)
	}
}

func TestRenameAndPrune(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "s"))
	t0 := time.Unix(1_700_000_000, 0)
	for i := range maxKept + 3 {
		at := t0.Add(time.Duration(i) * time.Minute)
		if _, err := s.Start(at, "g", "quiet", false); err != nil {
			t.Fatal(err)
		}
		s.Add(at, nil, map[string]Fan{"Old": {Pct: 30}}, nil)
		if _, err := s.Stop(); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.ids()); n > maxKept+1 {
		t.Fatalf("%d files", n)
	}
	s.Rename(map[string]string{"Old": "New"})
	x, err := s.Get(s.ids()[0])
	if err != nil || x.Samples[0].Fans["New"].Pct != 30 || len(x.Samples[0].Fans) != 1 {
		t.Fatalf("%v %+v", err, x.Samples)
	}
}

// Seen with a card that has its own fan: the case fans went from 45 to 95 %
// and the temperature did not move.
func TestFansThatCoolNothingAreKeptLow(t *testing.T) {
	x := Session{Name: "Game", Learn: true}
	at := int64(1_700_000_000)
	for _, step := range [][2]float64{{45, 66}, {80, 66.4}, {60, 65.8}, {95, 66.2}} {
		for range 90 {
			x.Samples = append(x.Samples, Sample{T: at, Temps: map[string]float64{Hottest: step[1]}, Fans: map[string]Fan{"Rear": {Pct: int(step[0])}}})
			at += 2
		}
	}
	x.Start, x.End = x.Samples[0].T, at
	for _, p := range Propose([]Session{x}) {
		if p.PowerPct > 45 || p.PredictedC == 0 || !strings.Contains(p.Note, "no measurable difference") {
			t.Fatalf("%+v", p)
		}
	}
	if r := Analyse(x, Targets{CPU: 72, GPU: 72}); r.Fans[0].Swings != 0 {
		t.Fatalf("learning steps counted as swings: %+v", r.Fans)
	}
}

func TestLoadIsReportedAndBehaviourChangesAreSplit(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "s"))
	t0 := time.Unix(1_700_000_000, 0)
	if _, err := s.Start(t0, "Game", "balanced", false); err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		e := Extra{Behaviour: "balanced", Load: map[string]float64{"CPU": 20, "GPU vDSH": 90}, Power: map[string]float64{"GPU vDSH": 150}}
		if i >= 100 {
			e.Behaviour = "quiet"
		}
		if i >= 180 {
			e.Behaviour = ""
		}
		s.Add(t0.Add(time.Duration(i)*step), map[string]float64{Hottest: 60}, map[string]Fan{"Rear": {Pct: 30}}, nil, e)
	}
	done, _ := s.Stop()
	x, err := s.Get(done.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := Analyse(x, Targets{CPU: 72, GPU: 72})
	if len(r.Loads) != 2 || r.Loads[1].Name != "GPU vDSH" || r.Loads[1].Avg != 90 || r.Powers[0].Max != 150 {
		t.Fatalf("%+v %+v", r.Loads, r.Powers)
	}
	if !strings.Contains(strings.Join(r.Advice, " "), "Balanced, Quiet, BIOS") {
		t.Fatalf("%v", r.Advice)
	}
	g := Judge([]Session{x}, Targets{CPU: 72, GPU: 72})
	got := map[string]int{}
	for _, tr := range g.Trials {
		got[tr.Behaviour] = int(tr.Seconds)
	}
	if len(got) != 3 || got["balanced"] < 190 || got["quiet"] < 150 || got[""] < 30 {
		t.Fatalf("%+v", g.Trials)
	}
}

// Seen in a real game: the curve drove the fans up as it got hotter, and that
// was read as fans that cool nothing.
func TestAFollowedCurveTeachesNothing(t *testing.T) {
	x := Session{Name: "Game"}
	at := int64(1_700_000_000)
	for i := range 40 {
		temp, pct := 68.0, 45
		if i%8 >= 4 {
			temp, pct = 76, 75
		}
		for range 30 {
			x.Samples = append(x.Samples, Sample{T: at, Temps: map[string]float64{Hottest: temp}, Fans: map[string]Fan{"Rear": {Pct: pct}}})
			at += 2
		}
	}
	for _, p := range Propose([]Session{x}) {
		if p.PredictedC != 0 || !strings.Contains(p.Note, "followed their curve") {
			t.Fatalf("%+v", p)
		}
	}
}
