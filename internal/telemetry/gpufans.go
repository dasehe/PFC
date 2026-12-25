// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import (
	"errors"
	"os"
	"strings"
	"time"
)

// GPUDirective is the fan setting the server asks the guest to apply to a GPU.
type GPUDirective struct {
	Mode string `json:"mode"` // "auto" or "manual"
	PWM  int    `json:"pwm"`
}

// GPUFans applies server directives and hands GPU fans back to the driver when
// the server stops answering, stops asking, or the agent exits. A GPU must
// never stay at an old manual speed with nobody watching its temperature.
type GPUFans struct {
	Apply  func(gpuID, mode string, pwm int) error
	Expiry time.Duration
	// StatePath, when set, lists GPUs left in manual so that a restarted agent
	// can release them after being killed.
	StatePath string

	applied  map[string]GPUDirective
	lastSeen time.Time
}

func (g *GPUFans) save() {
	if g.StatePath == "" {
		return
	}
	var manual []string
	for id, d := range g.applied {
		if d.Mode != "auto" {
			manual = append(manual, id)
		}
	}
	if len(manual) == 0 {
		_ = os.Remove(g.StatePath)
		return
	}
	_ = os.WriteFile(g.StatePath, []byte(strings.Join(manual, "\n")), 0o600)
}

// Recover releases whatever a previous run of the agent left in manual.
func (g *GPUFans) Recover() error {
	if g.StatePath == "" {
		return nil
	}
	data, err := os.ReadFile(g.StatePath)
	if err != nil {
		return nil
	}
	if g.applied == nil {
		g.applied = map[string]GPUDirective{}
	}
	for _, id := range strings.Fields(string(data)) {
		g.applied[id] = GPUDirective{Mode: "manual"}
	}
	err = g.ReleaseAll()
	g.save()
	return err
}

// HotGPUTempC is where the guest stops honouring a fixed duty on its own.
const HotGPUTempC = 88

// Guard hands a GPU back to its driver while it is too hot for a fixed speed.
func Guard(want map[string]GPUDirective, gpus []GPUInfo) map[string]GPUDirective {
	for _, g := range gpus {
		d, ok := want[g.ID]
		if ok && d.PWM < 100 && max(g.TempEdgeC, g.TempHotspotC-15) >= HotGPUTempC {
			want[g.ID] = GPUDirective{Mode: "auto"}
		}
	}
	return want
}

// Sync applies the directives from a successful heartbeat.
func (g *GPUFans) Sync(want map[string]GPUDirective, now time.Time) error {
	g.lastSeen = now
	if g.applied == nil {
		g.applied = map[string]GPUDirective{}
	}
	var errs []error
	for id, d := range want {
		if prev, ok := g.applied[id]; ok && prev == d {
			continue
		}
		if err := g.Apply(id, d.Mode, d.PWM); err != nil {
			errs = append(errs, err)
			if d.Mode != "auto" { // may be half applied: keep it releasable
				g.applied[id] = GPUDirective{Mode: "failed"}
			}
			continue
		}
		g.applied[id] = d
	}
	for id := range g.applied {
		if _, ok := want[id]; !ok {
			errs = append(errs, g.release(id))
		}
	}
	g.save()
	return errors.Join(errs...)
}

// Lost is called after a failed heartbeat.
func (g *GPUFans) Lost(now time.Time) error {
	if now.Sub(g.lastSeen) < g.Expiry {
		return nil
	}
	return g.ReleaseAll()
}

// ReleaseAll returns every GPU fan PFC touched to automatic control.
func (g *GPUFans) ReleaseAll() error {
	var errs []error
	for id := range g.applied {
		errs = append(errs, g.release(id))
	}
	g.save()
	return errors.Join(errs...)
}

func (g *GPUFans) release(id string) error {
	if g.applied[id].Mode != "auto" {
		if err := g.Apply(id, "auto", 0); err != nil {
			return err // stays listed, retried later
		}
	}
	delete(g.applied, id)
	return nil
}
