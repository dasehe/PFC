// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/history"
)

// smooth is an exponential average of the temperature with a time constant.
func (st *fanRuntimeState) smooth(tempC, responseS, dt float64) float64 {
	if responseS <= 0 || !st.smoothed {
		st.smoothC, st.smoothed = tempC, true
		return tempC
	}
	st.smoothC += (tempC - st.smoothC) * min(1, dt/responseS)
	return st.smoothC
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
			for _, s := range vm.Sensors {
				if key := "GPU " + name; strings.HasPrefix(s.ID, "gpu") && s.TempC > temps[key] {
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
	}
}
