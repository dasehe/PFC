// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Package history keeps recent temperatures and fan speeds for the charts.
package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// Step is the fine sampling interval; Coarse the long term one. Recent
	// samples every second serve the short charts and stay in memory only.
	recentStep  = time.Second
	recentKeep  = 30 * time.Minute
	Step        = 10 * time.Second
	Coarse      = 5 * time.Minute
	fineKeep    = 24 * time.Hour
	coarseKeep  = 7 * 24 * time.Hour
	maxReturned = 360
)

// Sample is one moment: temperatures in Celsius and fan speeds in RPM, by name.
type Sample struct {
	T     int64              `json:"t"`
	Temps map[string]float64 `json:"temps,omitempty"`
	RPM   map[string]float64 `json:"rpm,omitempty"`
	// FanTemps is, by fan name, the temperature that fan was following.
	FanTemps map[string]float64 `json:"fan_temps,omitempty"`
	// Load is how busy the processor and the cards were, in percent.
	Load map[string]float64 `json:"load,omitempty"`
	// CardFan is the fan of each graphics card, in percent of its power.
	CardFan map[string]float64 `json:"card_fan,omitempty"`
}

// Store holds the samples in memory and saves them to disk now and then.
type Store struct {
	mu     sync.Mutex
	path   string
	Fine   []Sample `json:"fine"`
	Long   []Sample `json:"long"`
	lastIn time.Time
	recent []Sample
	lastAt time.Time // of the last recent sample
}

// Open loads a previous history; a missing or damaged file starts empty.
func Open(path string) *Store {
	s := &Store{path: path}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, s) != nil {
			s.Fine, s.Long = nil, nil
		}
	}
	return s
}

func trim(list []Sample, now time.Time, keep time.Duration) []Sample {
	limit := now.Add(-keep).Unix()
	i := 0
	for i < len(list) && list[i].T < limit {
		i++
	}
	return list[i:]
}

// Add records a sample in each series whose interval has passed.
func (s *Store) Add(now time.Time, temps, rpm map[string]float64, fanTemps ...map[string]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sample := Sample{T: now.Unix(), Temps: temps, RPM: rpm}
	if len(fanTemps) > 0 {
		sample.FanTemps = fanTemps[0]
	}
	if now.Sub(s.lastAt) >= recentStep/2 {
		s.lastAt = now
		s.recent = trim(append(s.recent, sample), now, recentKeep)
	}
	if now.Sub(s.lastIn) < Step-time.Second {
		return
	}
	s.lastIn = now
	s.Fine = trim(append(s.Fine, sample), now, fineKeep)
	if len(s.Long) == 0 || now.Unix()-s.Long[len(s.Long)-1].T >= int64(Coarse/time.Second) {
		s.Long = trim(append(s.Long, sample), now, coarseKeep)
	}
}

// Range returns the samples of the last span, thinned to a chartable amount.
func (s *Store) Range(now time.Time, span time.Duration) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.Fine
	switch {
	case span > fineKeep:
		src = s.Long
	case span <= recentKeep && len(s.recent) > 0:
		// Right after a restart the saved samples cover what is missing.
		i := 0
		for i < len(s.Fine) && s.Fine[i].T < s.recent[0].T {
			i++
		}
		src = append(s.Fine[:i:i], s.recent...)
	}
	src = trim(src, now, span)
	every := max(1, (len(src)+maxReturned-1)/maxReturned)
	out := []Sample{}
	for i := max(0, len(src)-1) % every; i < len(src); i += every { // keeps the newest
		out = append(out, src[i])
	}
	return out
}

// Save writes the history atomically.
func (s *Store) Save() error {
	s.mu.Lock()
	data, err := json.Marshal(s)
	s.mu.Unlock()
	if err != nil || s.path == "" {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Clear forgets every sample, also on disk.
func (s *Store) Clear() {
	s.mu.Lock()
	s.Fine, s.Long, s.recent = nil, nil, nil
	s.lastIn, s.lastAt = time.Time{}, time.Time{}
	s.mu.Unlock()
	_ = s.Save()
}

// Rename moves the readings of fans to their new names (old name to new), all
// at once, so two fans can swap theirs.
func (s *Store) Rename(names map[string]string) {
	move := func(m map[string]float64) map[string]float64 {
		if m == nil {
			return nil
		}
		// A new map: the series share the old ones.
		out := make(map[string]float64, len(m))
		for k, v := range m {
			if _, renamed := names[k]; !renamed {
				out[k] = v
			}
		}
		for from, to := range names {
			if v, ok := m[from]; ok {
				out[to] = v
			}
		}
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, series := range [][]Sample{s.Fine, s.Long, s.recent} {
		for i := range series {
			series[i].RPM, series[i].FanTemps = move(series[i].RPM), move(series[i].FanTemps)
		}
	}
}

// AddLoad completes the samples just added at now with the load and the card
// fans.
func (s *Store) AddLoad(now time.Time, load map[string]float64, cardFan ...map[string]float64) {
	var fans map[string]float64
	if len(cardFan) > 0 {
		fans = cardFan[0]
	}
	if len(load) == 0 && len(fans) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, series := range [][]Sample{s.Fine, s.Long, s.recent} {
		if n := len(series); n > 0 && series[n-1].T == now.Unix() {
			series[n-1].Load, series[n-1].CardFan = load, fans
		}
	}
}
