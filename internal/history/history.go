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
	// Step is the fine sampling interval; Coarse the long term one.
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
}

// Store holds the samples in memory and saves them to disk now and then.
type Store struct {
	mu     sync.Mutex
	path   string
	Fine   []Sample `json:"fine"`
	Long   []Sample `json:"long"`
	lastIn time.Time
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

// Add records a sample if the fine interval has passed.
func (s *Store) Add(now time.Time, temps, rpm map[string]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.lastIn) < Step-time.Second {
		return
	}
	s.lastIn = now
	sample := Sample{T: now.Unix(), Temps: temps, RPM: rpm}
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
	if span > fineKeep {
		src = s.Long
	}
	src = trim(src, now, span)
	every := max(1, (len(src)+maxReturned-1)/maxReturned)
	out := []Sample{}
	for i := 0; i < len(src); i += every {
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
