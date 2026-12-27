// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package history

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSamplingRetentionThinningAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.json")
	s := Open(path)
	t0 := time.Unix(1_700_000_000, 0)
	for i := range 30 * 360 { // 30 hours, one call per 10 s
		now := t0.Add(time.Duration(i) * Step)
		s.Add(now, map[string]float64{"CPU": 40}, nil)
		s.Add(now.Add(time.Second), map[string]float64{"CPU": 99}, nil) // too soon: ignored
	}
	now := t0.Add(30 * time.Hour)
	if n := len(s.Range(now, time.Hour)); n < 300 || n > maxReturned {
		t.Fatalf("hour: %d", n)
	}
	if first := s.Range(now, 24*time.Hour)[0].T; now.Unix()-first > 24*3600+10 {
		t.Fatal("day range too long")
	}
	if first := s.Range(now, 48*time.Hour)[0].T; now.Unix()-first < 29*3600 {
		t.Fatal("long history lost")
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if len(Open(path).Range(now, time.Hour)) == 0 {
		t.Fatal("not persisted")
	}
}

func TestShortRangesAreSampledEverySecond(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.json")
	s := Open(path)
	t0 := time.Unix(1_700_000_000, 0)
	for i := range 3600 {
		s.Add(t0.Add(time.Duration(i)*time.Second), map[string]float64{"CPU": float64(i)}, nil)
	}
	now := t0.Add(3599 * time.Second)
	for span, least := range map[time.Duration]int{time.Minute: 60, 5 * time.Minute: 300, 10 * time.Minute: 300, 30 * time.Minute: 300} {
		got := s.Range(now, span)
		if len(got) < least || len(got) > maxReturned+1 {
			t.Fatalf("%v: %d samples", span, len(got))
		}
		if got[len(got)-1].T != now.Unix() {
			t.Fatalf("%v: newest sample dropped", span)
		}
	}
	// After a restart only the saved samples exist, then both are joined.
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	r := Open(path)
	if n := len(r.Range(now, 5*time.Minute)); n < 30 {
		t.Fatalf("after restart: %d", n)
	}
	r.Add(now.Add(20*time.Second), nil, nil)
	got := r.Range(now.Add(20*time.Second), 5*time.Minute)
	for i := 1; i < len(got); i++ {
		if got[i].T <= got[i-1].T {
			t.Fatal("samples out of order after joining")
		}
	}
	if len(got) < 29 {
		t.Fatalf("joined: %d", len(got))
	}
}

func TestKeepsTheTemperatureEachFanFollows(t *testing.T) {
	s := Open("")
	now := time.Unix(1_700_000_000, 0)
	s.Add(now, nil, map[string]float64{"Fan": 900}, map[string]float64{"Fan": 55})
	if got := s.Range(now, time.Minute); len(got) != 1 || got[0].FanTemps["Fan"] != 55 {
		t.Fatalf("%+v", got)
	}
}

func TestRenamingKeepsAFansReadings(t *testing.T) {
	s := Open("")
	now := time.Unix(1_700_000_000, 0)
	s.Add(now, nil, map[string]float64{"A": 1, "B": 2}, map[string]float64{"A": 40, "B": 50})
	s.Rename(map[string]string{"A": "B", "B": "A"}) // swapped names
	for _, span := range []time.Duration{time.Minute, time.Hour, 48 * time.Hour} {
		got := s.Range(now, span)
		if len(got) != 1 || got[0].RPM["B"] != 1 || got[0].RPM["A"] != 2 || got[0].FanTemps["B"] != 40 {
			t.Fatalf("%v: %+v", span, got)
		}
	}
}
