// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Package pve asks a Proxmox host which guests are running.
package pve

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const every = 15 * time.Second

// Watcher keeps the last known state of every VM and container by name.
type Watcher struct {
	mu      sync.RWMutex
	running map[string]bool
	run     func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// New returns a watcher that uses qm and pct.
func New() *Watcher {
	return &Watcher{running: map[string]bool{}, run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	}}
}

// Run refreshes until ctx ends. On hosts without Proxmox nothing is ever known.
func (w *Watcher) Run(ctx context.Context) {
	for {
		w.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (w *Watcher) refresh(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	state := map[string]bool{}
	if out, err := w.run(c, "qm", "list"); err == nil {
		// VMID NAME STATUS ...
		for _, f := range rows(out) {
			if len(f) >= 3 {
				state[strings.ToLower(f[1])] = f[2] == "running"
			}
		}
	}
	if out, err := w.run(c, "pct", "list"); err == nil {
		// VMID Status [Lock] Name
		for _, f := range rows(out) {
			if len(f) >= 3 {
				state[strings.ToLower(f[len(f)-1])] = f[1] == "running"
			}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.running = state
}

func rows(out []byte) (rows [][]string) {
	for i, line := range strings.Split(string(out), "\n") {
		if i > 0 {
			rows = append(rows, strings.Fields(line))
		}
	}
	return rows
}

// State reports whether the named guest runs, and whether it is known at all.
func (w *Watcher) State(name string) (running, known bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	running, known = w.running[strings.ToLower(name)]
	return running, known
}
