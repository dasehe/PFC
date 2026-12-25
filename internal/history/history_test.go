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
