// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Package alerts turns cooling problems into events and notifications.
package alerts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxEvents = 100
	// settle is how long a condition must hold, or be gone, before it counts.
	settle = 10 * time.Second
)

// Settings says where notifications go. Both are optional.
type Settings struct {
	NtfyURL    string `json:"ntfy_url,omitempty"`    // e.g. https://ntfy.sh/my-topic
	WebhookURL string `json:"webhook_url,omitempty"` // receives a JSON object
}

// Condition is a problem present right now.
type Condition struct {
	Message string
	// Urgent conditions are reported without waiting.
	Urgent bool
}

// Event is one change: a problem appearing or being solved.
type Event struct {
	Time     time.Time `json:"time"`
	Key      string    `json:"key"`
	Message  string    `json:"message"`
	Resolved bool      `json:"resolved"`
}

type tracked struct {
	Condition
	since  time.Time
	gone   time.Time
	raised bool
}

// Manager tracks conditions and sends notifications.
type Manager struct {
	mu        sync.Mutex
	settings  func() Settings
	state     map[string]*tracked
	events    []Event
	lastError string
	host      string
	client    *http.Client
}

// New returns a manager reading its destinations through settings.
func New(settings func() Settings) *Manager {
	host, _ := os.Hostname()
	return &Manager{settings: settings, state: map[string]*tracked{}, host: host, client: &http.Client{Timeout: 8 * time.Second}}
}

// Update receives every condition currently present.
func (m *Manager) Update(now time.Time, present map[string]Condition) {
	m.mu.Lock()
	var fired []Event
	for key, c := range present {
		t := m.state[key]
		if t == nil {
			t = &tracked{since: now}
			m.state[key] = t
		}
		t.Condition, t.gone = c, time.Time{}
		if !t.raised && (c.Urgent || now.Sub(t.since) >= settle) {
			t.raised = true
			fired = append(fired, Event{Time: now, Key: key, Message: c.Message})
		}
	}
	for key, t := range m.state {
		if _, ok := present[key]; ok {
			continue
		}
		if !t.raised {
			delete(m.state, key)
			continue
		}
		if t.gone.IsZero() {
			t.gone = now
		}
		if now.Sub(t.gone) >= settle {
			delete(m.state, key)
			fired = append(fired, Event{Time: now, Key: key, Message: "Solved: " + t.Message, Resolved: true})
		}
	}
	m.events = append(m.events, fired...)
	if len(m.events) > maxEvents {
		m.events = m.events[len(m.events)-maxEvents:]
	}
	m.mu.Unlock()
	for _, e := range fired {
		go m.send(e)
	}
}

// Snapshot returns recent events (newest first), active keys and the last delivery error.
func (m *Manager) Snapshot() (events []Event, active []string, lastError string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	events = []Event{}
	for i := len(m.events) - 1; i >= 0; i-- {
		events = append(events, m.events[i])
	}
	active = []string{}
	for key, t := range m.state {
		if t.raised {
			active = append(active, key)
		}
	}
	sort.Strings(active)
	return events, active, m.lastError
}

// Test sends a test notification and reports the delivery result.
func (m *Manager) Test() error {
	return m.send(Event{Time: time.Now(), Key: "test", Message: "Test notification from PFC"})
}

// ValidURL accepts empty or http(s) destinations.
func ValidURL(s string) bool {
	if s == "" {
		return true
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (m *Manager) send(e Event) error {
	st := m.settings()
	var errs []string
	post := func(target, contentType string, body []byte, headers map[string]string) {
		req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", contentType)
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			var resp *http.Response
			if resp, err = m.client.Do(req); err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode >= 300 {
					err = fmt.Errorf("%s", resp.Status)
				}
			}
		}
		if err != nil {
			// The URL may hold a secret: report the host only.
			u, _ := url.Parse(target)
			if ue, ok := err.(*url.Error); ok {
				err = ue.Err
			}
			errs = append(errs, fmt.Sprintf("%s: %v", u.Host, err))
		}
	}
	if st.NtfyURL != "" {
		tags, priority := "warning", "high"
		if e.Resolved {
			tags, priority = "white_check_mark", "default"
		}
		post(st.NtfyURL, "text/plain; charset=utf-8", []byte(e.Message), map[string]string{"Title": "PFC " + m.host, "Tags": tags, "Priority": priority})
	}
	if st.WebhookURL != "" {
		body, _ := json.Marshal(map[string]any{"host": m.host, "key": e.Key, "message": e.Message, "resolved": e.Resolved, "time": e.Time.Format(time.RFC3339)})
		post(st.WebhookURL, "application/json", body, nil)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastError = strings.Join(errs, "; ")
	if len(errs) > 0 {
		return fmt.Errorf("%s", m.lastError)
	}
	return nil
}

// Reset forgets open conditions and past events.
func (m *Manager) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.events, m.lastError = map[string]*tracked{}, nil, ""
}
