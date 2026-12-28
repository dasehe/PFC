// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Package sessions records what the machine does while the user plays or
// works, so the cooling can be judged and tuned against a real load.
package sessions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	step      = 2 * time.Second
	maxLength = 6 * time.Hour
	saveEvery = time.Minute
	maxKept   = 100
	maxReturn = 600
)

// Fan is one fan at one moment.
type Fan struct {
	Pct int `json:"pct"`
	RPM int `json:"rpm"`
	// Fixed: a pump or a hand set fan, which learning never moves.
	Fixed bool `json:"fixed,omitempty"`
}

// Sample is one moment of a session.
type Sample struct {
	T     int64              `json:"t"`
	Temps map[string]float64 `json:"temps,omitempty"`
	Fans  map[string]Fan     `json:"fans,omitempty"`
	// Spots is the hottest point of each graphics card that reports it.
	Spots map[string]float64 `json:"spots,omitempty"`
	// Load (percent) and Power (watts): "CPU" is the host, "GPU x" a card and
	// "VM x" the processor inside a guest.
	Load  map[string]float64 `json:"load,omitempty"`
	Power map[string]float64 `json:"power,omitempty"`
	// Mode is the behaviour at this moment, empty when it is the session's.
	Mode string `json:"mode,omitempty"`
}

// BIOS marks the moments the motherboard was in control.
const BIOS = "bios"

// Extra is what a moment may carry besides temperatures and fans.
type Extra struct {
	Spots, Load, Power map[string]float64
	// Behaviour in use right now, empty under BIOS.
	Behaviour string
}

// behaviourAt names the behaviour of a moment of x, empty for BIOS.
func behaviourAt(x Session, p Sample) string {
	switch p.Mode {
	case "":
		return x.Behaviour
	case BIOS:
		return ""
	}
	return p.Mode
}

// Session is one recording.
type Session struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Behaviour string   `json:"behaviour"`
	Machines  []string `json:"machines,omitempty"`
	Start     int64    `json:"start"`
	End       int64    `json:"end"`
	Active    bool     `json:"active"`
	// Learn: PFC tries different fan speeds while this one is recorded.
	Learn   bool     `json:"learn,omitempty"`
	Samples []Sample `json:"samples,omitempty"`
}

// ErrNotFound means there is no such session.
var ErrNotFound = errors.New("no such session")

// Store keeps the recordings, one file each.
type Store struct {
	mu     sync.Mutex
	dir    string
	active *Session
	lastIn time.Time
	saved  time.Time
}

// Open uses dir, which is created on the first recording.
func Open(dir string) *Store { return &Store{dir: dir} }

// Start begins a recording.
func (s *Store) Start(now time.Time, name, behaviour string, learn bool) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil {
		return Session{}, errors.New("a session is already being recorded")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Session"
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	s.active = &Session{ID: strconv.FormatInt(now.UnixMilli(), 10), Name: name, Behaviour: behaviour, Start: now.Unix(), End: now.Unix(), Active: true, Learn: learn}
	s.lastIn = time.Time{}
	if err := s.write(*s.active); err != nil {
		s.active = nil
		return Session{}, err
	}
	s.saved = now
	s.prune()
	return s.summary(*s.active), nil
}

// Add records a moment of the running session, if there is one.
func (s *Store) Add(now time.Time, temps map[string]float64, fans map[string]Fan, machines []string, more ...Extra) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.active
	if a == nil || now.Sub(s.lastIn) < step-step/4 {
		return
	}
	s.lastIn = now
	x := Sample{T: now.Unix(), Temps: temps, Fans: fans}
	for _, m := range more {
		x.Spots, x.Load, x.Power = m.Spots, m.Load, m.Power
		if m.Behaviour != a.Behaviour {
			x.Mode = m.Behaviour
			if x.Mode == "" {
				x.Mode = BIOS
			}
		}
	}
	a.Samples = append(a.Samples, x)
	a.End = now.Unix()
	for _, m := range machines {
		if !slices.Contains(a.Machines, m) {
			a.Machines = append(a.Machines, m)
		}
	}
	if now.Sub(time.Unix(a.Start, 0)) >= maxLength {
		s.finish()
	} else if now.Sub(s.saved) >= saveEvery {
		_ = s.write(*a)
		s.saved = now
	}
}

// Recording is the name of the running session, empty if none.
func (s *Store) Recording() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		return ""
	}
	return s.active.Name
}

// Stop ends the running session.
func (s *Store) Stop() (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		return Session{}, errors.New("nothing is being recorded")
	}
	done := s.summary(*s.active)
	done.Active = false
	return done, s.finish()
}

func (s *Store) finish() error {
	a := s.active
	s.active = nil
	a.Active = false
	return s.write(*a)
}

func (s *Store) summary(x Session) Session {
	x.Samples = nil
	return x
}

func (s *Store) path(id string) (string, error) {
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return "", ErrNotFound
	}
	return filepath.Join(s.dir, id+".json"), nil
}

func (s *Store) write(x Session) error {
	p, err := s.path(x.ID)
	if err != nil {
		return err
	}
	data, err := json.Marshal(x)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(p+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

func (s *Store) read(id string) (Session, error) {
	if s.active != nil && s.active.ID == id {
		x := *s.active
		x.Samples = slices.Clone(x.Samples)
		return x, nil
	}
	p, err := s.path(id)
	if err != nil {
		return Session{}, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return Session{}, ErrNotFound
	}
	var x Session
	if err := json.Unmarshal(data, &x); err != nil {
		return Session{}, err
	}
	x.Active = false // cut short by a restart
	return x, nil
}

func (s *Store) ids() []string {
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.json"))
	var ids []string
	for _, f := range files {
		ids = append(ids, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	slices.SortFunc(ids, func(a, b string) int { return strings.Compare(b, a) }) // newest first
	return ids
}

// List returns the sessions without their samples, newest first.
func (s *Store) List() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Session{}
	for _, id := range s.ids() {
		if x, err := s.read(id); err == nil && len(out) < maxKept {
			out = append(out, s.summary(x))
		}
	}
	return out
}

// Get returns one session with all its samples.
func (s *Store) Get(id string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

// Delete removes a session; the one being recorded is stopped first.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil && s.active.ID == id {
		s.active = nil
	}
	p, err := s.path(id)
	if err != nil {
		return err
	}
	if os.Remove(p) != nil {
		return ErrNotFound
	}
	return nil
}

// Clear forgets every recording.
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = nil
	for _, id := range s.ids() {
		if p, err := s.path(id); err == nil {
			_ = os.Remove(p)
		}
	}
}

// Thin reduces samples to a chartable amount, keeping the last one.
func Thin(in []Sample) []Sample {
	every := max(1, (len(in)+maxReturn-1)/maxReturn)
	out := []Sample{}
	for i := max(0, len(in)-1) % every; i < len(in); i += every {
		out = append(out, in[i])
	}
	return out
}

const (
	learnWarmup = 3 * time.Minute // on the usual curves first
	learnStep   = 3 * time.Minute
)

// learnPowers are the fan powers tried in turn, far apart to tell them apart.
var learnPowers = []int{45, 80, 60, 95}

// Learning returns the fan power the running session asks to try now.
func (s *Store) Learning(now time.Time) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.active
	if a == nil || !a.Learn {
		return 0, false
	}
	t := now.Sub(time.Unix(a.Start, 0)) - learnWarmup
	if t < 0 {
		return 0, false
	}
	return learnPowers[int(t/learnStep)%len(learnPowers)], true
}

// Rename moves the fans of every recording to their new names (old to new).
func (s *Store) Rename(names map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	move := func(x *Session) bool {
		changed := false
		for i := range x.Samples {
			old := x.Samples[i].Fans
			fans := make(map[string]Fan, len(old))
			for k, v := range old {
				if _, renamed := names[k]; !renamed {
					fans[k] = v
				}
			}
			for from, to := range names {
				if v, ok := old[from]; ok {
					fans[to], changed = v, true
				}
			}
			x.Samples[i].Fans = fans
		}
		return changed
	}
	for _, id := range s.ids() {
		if s.active != nil && s.active.ID == id {
			continue
		}
		if x, err := s.read(id); err == nil && move(&x) {
			_ = s.write(x)
		}
	}
	if s.active != nil {
		move(s.active)
	}
}

// prune removes the oldest recordings beyond the number kept. Callers hold s.mu.
func (s *Store) prune() {
	ids := s.ids()
	for i := maxKept; i < len(ids); i++ {
		if p, err := s.path(ids[i]); err == nil {
			_ = os.Remove(p)
		}
	}
}
