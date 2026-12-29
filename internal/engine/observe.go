// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/history"
	"github.com/dasehe/pfc/internal/sessions"
)

// smooth is an exponential average of the temperature with a time constant.
func (st *fanRuntimeState) smooth(tempC, responseS, dt float64) float64 {
	if responseS <= 0 || !st.smoothed {
		st.smoothC, st.smoothed = tempC, true
		return tempC
	}
	st.smoothC += (tempC - st.smoothC) * min(1, dt/responseS)
	// Averaging hides short spikes, not a rise that stays: once the reading has
	// been far above for a few seconds, the average follows close behind.
	if tempC-st.smoothC <= maxRiseLagC {
		st.risingS = 0
	} else if st.risingS += dt; st.risingS >= riseHoldS {
		st.smoothC = tempC - maxRiseLagC
	}
	return st.smoothC
}

const (
	// maxRiseLagC is how far under the reading an averaged temperature may be.
	maxRiseLagC = 8.0
	riseHoldS   = 4.0
	// urgentMarginC below the emergency temperature, curves act on the reading
	// itself and speed up at once, whatever their response settings say.
	urgentMarginC = 10.0
)

// follow is what a curve asks for at this reading.
func (st *fanRuntimeState) follow(curve config.CurveConfig, tempC, criticalC, dt float64) int {
	smoothed := st.smooth(tempC, curve.ResponseS, dt)
	if tempC >= criticalC-urgentMarginC {
		st.smoothC, smoothed, curve.RampUpPctPerS = tempC, tempC, 0
	}
	return evalCurveWithSmoothing(curve, smoothed, st, dt)
}

// Observe connects the alert manager and the history store.
func (e *Engine) Observe(a *alerts.Manager, h *history.Store) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.alerts, e.history, e.seenVMs = a, h, map[string]bool{}
}

// SetVMPower plugs in the hypervisor, so a machine that was shut down on
// purpose does not raise an alert.
func (e *Engine) SetVMPower(f func(name string) (running, known bool)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vmPower = f
}

func (e *Engine) poweredOff(name string) bool {
	if e.vmPower == nil {
		return false
	}
	running, known := e.vmPower(name)
	return known && !running
}

// AlertSettings returns where notifications go.
func (e *Engine) AlertSettings() alerts.Settings {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.Alerts
}

// SetAlertSettings persists the notification destinations.
func (e *Engine) SetAlertSettings(s alerts.Settings) error {
	if !alerts.ValidURL(s.NtfyURL) || !alerts.ValidURL(s.WebhookURL) {
		return fmt.Errorf("%w: notification addresses must be http or https URLs", config.ErrInvalid)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Alerts = s
	return config.Save(e.cfgPath, e.cfg)
}

// Alerts and History expose the observers to the API.
func (e *Engine) Alerts() *alerts.Manager { return e.alerts }

func (e *Engine) History() *history.Store { return e.history }

// observe runs at the end of every tick, with e.mu held.
func (e *Engine) observe(now time.Time, fans []FanStatus, failSafe bool, maxTemp float64, vms map[string]VMTelemetry) {
	e.hostLoad = e.hostCPU.Percent()
	// Measurements drive the fans and load the machine on purpose: not a session.
	if e.sessions != nil && !e.measuringLocked() && e.identify == nil {
		e.recordLocked(now, fans, vms)
	}
	if e.alerts != nil {
		present := map[string]alerts.Condition{}
		if failSafe {
			present["failsafe"] = alerts.Condition{Message: fmt.Sprintf("Emergency cooling: %.0f C, fans at 100%%", maxTemp), Urgent: true}
		}
		for _, f := range fans {
			name := f.Name
			if name == "" {
				name = f.ID
			}
			if f.LastError != "" {
				present["fan:"+f.ID] = alerts.Condition{Message: name + ": " + f.LastError}
			}
			if strings.HasPrefix(f.SourceLabel, "No live sensor") {
				present["sensor:"+f.ID] = alerts.Condition{Message: name + " has no temperature sensor (" + f.SourceLabel + ")"}
			}
		}
		for _, vm := range e.cfg.VMs {
			if _, live := vms[vm.Name]; live {
				e.seenVMs[vm.Name] = true
			} else if vm.Enabled && e.seenVMs[vm.Name] && e.cfg.Mode != config.ModeBIOS && !e.poweredOff(vm.Name) {
				present["vm:"+vm.Name] = alerts.Condition{Message: "VM " + vm.Name + " stopped reporting its sensors"}
			}
		}
		e.alerts.Update(now, present)
	}
	if e.history != nil {
		temps, rpm := map[string]float64{}, map[string]float64{}
		for _, t := range e.lastSnap.Temps {
			if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && t.TempC > temps["CPU"] {
				temps["CPU"] = t.TempC
			}
		}
		for name, vm := range vms {
			key := "GPU " + name
			for _, g := range vm.GPUs {
				if g.TempEdgeC > temps[key] {
					temps[key] = g.TempEdgeC
				}
			}
			if temps[key] > 0 {
				continue
			}
			// Agents that list no cards: any graphics sensor but the hot ones.
			for _, s := range vm.Sensors {
				if strings.Contains(s.ID, "gpu") && !strings.Contains(s.ID, "hotspot") && !strings.Contains(s.ID, "mem") && s.TempC > temps[key] {
					temps[key] = s.TempC
				}
			}
		}
		fanTemps := map[string]float64{}
		for _, f := range fans {
			key := f.Name
			if key == "" {
				key = f.ID
			}
			if _, dup := rpm[key]; dup {
				key += " (" + f.ID + ")"
			}
			rpm[key] = float64(f.RPM)
			if f.SourceTempC != nil {
				fanTemps[key] = *f.SourceTempC
			}
		}
		e.history.Add(now, temps, rpm, fanTemps)
		load, cardFan := map[string]float64{}, map[string]float64{}
		if e.hostLoad != nil {
			load["CPU"] = float64(*e.hostLoad)
		}
		for name, vm := range vms {
			for _, g := range vm.GPUs {
				// A card whose fan PFC cannot drive reports none.
				if g.FanControl == nil || *g.FanControl || g.FanPct > 0 {
					cardFan["GPU "+name] = max(cardFan["GPU "+name], float64(g.FanPct))
				}
				if g.LoadPct != nil {
					load["GPU "+name] = max(load["GPU "+name], float64(*g.LoadPct))
				}
			}
		}
		e.history.AddLoad(now, load, cardFan)
	}
}

// historyKeys is the name each fan has in the history: its own, with the id
// added when another one before it is called the same.
func historyKeys(fans []config.FanConfig) map[string]string {
	keys, used := map[string]string{}, map[string]bool{}
	for _, f := range fans {
		key := f.Name
		if key == "" {
			key = f.ID
		}
		if used[key] {
			key += " (" + f.ID + ")"
		}
		used[key], keys[f.ID] = true, key
	}
	return keys
}

// renameInHistoryLocked keeps the charts of a renamed fan in one piece.
func (e *Engine) renameInHistoryLocked(next []config.FanConfig) {
	if e.history == nil {
		return
	}
	old, renamed := historyKeys(e.cfg.Fans), map[string]string{}
	for id, key := range historyKeys(next) {
		if before, ok := old[id]; ok && before != key {
			renamed[before] = key
		}
	}
	if len(renamed) > 0 {
		e.history.Rename(renamed)
		if e.sessions != nil {
			e.sessions.Rename(renamed)
		}
	}
}

// SetSessions connects the recorder of play and work sessions.
func (e *Engine) SetSessions(s *sessions.Store) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sessions = s
}

// Sessions exposes the recorder to the API.
func (e *Engine) Sessions() *sessions.Store { return e.sessions }

// recordLocked adds this moment to the running session.
func (e *Engine) recordLocked(now time.Time, fans []FanStatus, vms map[string]VMTelemetry) {
	temps, readings := map[string]float64{}, map[string]sessions.Fan{}
	hottest := func(name string, v float64) {
		if v > temps[name] {
			temps[name] = v
		}
	}
	if e.lastSnap != nil {
		for _, t := range e.lastSnap.Temps {
			switch t.Driver {
			case "k10temp", "coretemp", "zenpower":
				hottest("CPU", t.TempC)
				hottest(sessions.Hottest, t.TempC)
			case "nouveau", "amdgpu":
				if l := strings.ToLower(t.Label); !strings.Contains(l, "junction") && !strings.Contains(l, "mem") {
					hottest("GPU host", t.TempC)
					hottest(sessions.Hottest, t.TempC)
				}
			}
		}
	}
	var machines []string
	spots := map[string]float64{}
	for name, vm := range vms {
		machines = append(machines, name)
		for _, g := range vm.GPUs {
			if g.TempEdgeC > 0 {
				hottest("GPU "+name, g.TempEdgeC)
				if key := "GPU " + name; g.TempHotspotC > spots[key] {
					spots[key] = g.TempHotspotC
				}
				hottest(sessions.Hottest, g.TempEdgeC)
			}
		}
	}
	keys := historyKeys(e.cfg.Fans)
	for _, f := range fans {
		fixed := false
		for _, c := range e.cfg.Fans {
			if c.ID == f.ID {
				fixed = c.Kind == calib.KindPump || c.Mode == "manual"
			}
		}
		readings[keys[f.ID]] = sessions.Fan{Pct: f.TargetPWM, RPM: f.RPM, Fixed: fixed}
	}
	load, power := map[string]float64{}, map[string]float64{}
	if e.hostLoad != nil {
		load["CPU"] = float64(*e.hostLoad)
	}
	for name, vm := range vms {
		if vm.CPUPct != nil {
			load["VM "+name] = float64(*vm.CPUPct)
		}
		for _, g := range vm.GPUs {
			key := "GPU " + name
			if g.LoadPct != nil {
				load[key] = max(load[key], float64(*g.LoadPct))
			}
			if g.PowerW > 0 {
				power[key] += g.PowerW
			}
		}
	}
	behaviour := e.cfg.Preset
	if e.cfg.Mode == config.ModeBIOS {
		behaviour = ""
		for k, f := range readings {
			f.Fixed = true // the motherboard's doing: nothing to learn from
			readings[k] = f
		}
	}
	e.sessions.Add(now, temps, readings, machines, sessions.Extra{Spots: spots, Load: load, Power: power, Behaviour: behaviour})
}
