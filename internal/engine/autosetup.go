// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/autosetup"
	"github.com/dasehe/pfc/internal/config"
)

// AutoSetupState exposes live progress of the one-click Auto-Setup wizard.
type AutoSetupState struct {
	Active          bool     `json:"active"`
	Step            string   `json:"step"`
	ProgressPct     int      `json:"progress_pct"`
	Message         string   `json:"message"`
	Log             []string `json:"log"`
	FansAdded       int      `json:"fans_added"`
	CurvesCreated   int      `json:"curves_created"`
	ProfilesCreated int      `json:"profiles_created"`
	Error           string   `json:"error,omitempty"`
	Done            bool     `json:"done"`
}

func (e *Engine) AutoSetupStatus() *AutoSetupState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.autoSetup == nil {
		return nil
	}
	cp := *e.autoSetup
	cp.Log = append([]string(nil), e.autoSetup.Log...)
	return &cp
}

func (e *Engine) setAutoSetup(step string, pct int, msg string) {
	e.mu.Lock()
	if e.autoSetup != nil {
		e.autoSetup.Step = step
		e.autoSetup.ProgressPct = pct
		e.autoSetup.Message = msg
		e.autoSetup.Log = append(e.autoSetup.Log, fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), msg))
		if len(e.autoSetup.Log) > 80 {
			e.autoSetup.Log = e.autoSetup.Log[len(e.autoSetup.Log)-80:]
		}
	}
	e.mu.Unlock()
}

// StartAutoSetup runs the full automated setup pipeline asynchronously:
// diagnose -> optional driver install -> scan/add PWM fans -> optional 8-phase calibration -> curves -> profiles.
func (e *Engine) StartAutoSetup(installDrivers, calibrate bool) error {
	e.mu.Lock()
	if e.autoSetup != nil && e.autoSetup.Active {
		e.mu.Unlock()
		return fmt.Errorf("auto-setup is already running")
	}
	e.autoSetup = &AutoSetupState{
		Active:      true,
		Step:        "diagnosing",
		ProgressPct: 5,
		Message:     "Starting hardware & driver diagnosis...",
		Log:         []string{},
	}
	e.mu.Unlock()

	go func() {
		defer func() {
			e.mu.Lock()
			if e.autoSetup != nil {
				e.autoSetup.Active = false
				e.autoSetup.Done = true
				if e.autoSetup.ProgressPct < 100 && e.autoSetup.Error == "" {
					e.autoSetup.ProgressPct = 100
				}
			}
			e.mu.Unlock()
		}()

		// 1. Diagnose hardware and missing drivers
		rep := autosetup.Diagnose(e.hw)
		e.setAutoSetup("diagnosing", 10, fmt.Sprintf("%s %s (kernel %s) — %d temps, %d PWM", rep.BoardVendor, rep.BoardName, rep.Kernel, rep.TempCount, rep.PWMCount))

		// 2. Optionally install recommended missing drivers
		if installDrivers && rep.PWMCount == 0 {
			for _, act := range rep.Actions {
				if !act.Recommended {
					continue
				}
				e.setAutoSetup("installing-drivers", 20, fmt.Sprintf("Installing driver: %s (%s)...", act.Title, act.ID))
				out, err := autosetup.RunAction(context.Background(), act.ID)
				if err != nil {
					e.setAutoSetup("installing-drivers", 22, fmt.Sprintf("Driver %s warning: %v", act.ID, err))
					if strings.TrimSpace(out) != "" {
						e.setAutoSetup("installing-drivers", 22, lastLine(out))
					}
				} else {
					e.setAutoSetup("installing-drivers", 25, fmt.Sprintf("Installed %s successfully.", act.ID))
				}
			}
		}

		// 3. Scan hwmon and add active PWM channels not yet configured
		e.setAutoSetup("scanning", 32, "Scanning PWM channels and sensors...")
		snap, err := e.hw.Discover()
		if err != nil {
			e.mu.Lock()
			if e.autoSetup != nil {
				e.autoSetup.Error = err.Error()
			}
			e.mu.Unlock()
			e.setAutoSetup("error", 100, "Hardware scan failed: "+err.Error())
			return
		}

		var addedIDs []string
		e.mu.Lock()
		for _, hf := range snap.Fans {
			if hf.PWMChannel <= 0 {
				continue
			}
			exists := false
			for _, cf := range e.cfg.Fans {
				if cf.Driver == hf.Driver && cf.DevicePath == hf.DevicePath && cf.PWMChannel == hf.PWMChannel {
					exists = true
					break
				}
			}
			if exists {
				continue
			}
			rpm := hf.RPM
			if rpm == 0 {
				e.mu.Unlock()
				_ = e.hw.SetPWMPercent(hf.Driver, hf.DevicePath, hf.PWMChannel, 60)
				time.Sleep(2500 * time.Millisecond)
				if s2, err2 := e.hw.Discover(); err2 == nil {
					for _, f2 := range s2.Fans {
						if f2.Driver == hf.Driver && f2.DevicePath == hf.DevicePath && f2.PWMChannel == hf.PWMChannel {
							rpm = f2.RPM
							break
						}
					}
				}
				e.mu.Lock()
			}
			if rpm <= 0 {
				_ = e.hw.RestoreBIOS(hf.Driver, hf.DevicePath, hf.PWMChannel)
				continue // skip unconnected header
			}
			id := fmt.Sprintf("%s-pwm%d", hf.Driver, hf.PWMChannel)
			name := hf.Label
			if name == "" {
				name = fmt.Sprintf("Fan %d", hf.PWMChannel)
			}
			e.cfg.Fans = append(e.cfg.Fans, config.FanConfig{
				ID:         id,
				Name:       name,
				Driver:     hf.Driver,
				DevicePath: hf.DevicePath,
				PWMChannel: hf.PWMChannel,
				FanChannel: hf.FanChannel,
				Mode:       "curve",
				MinPWM:     20,
				MaxPWM:     100,
				ManualPWM:  50,
				Enabled:    true,
			})
			addedIDs = append(addedIDs, id)
		}
		if len(addedIDs) > 0 {
			e.autoSetup.FansAdded = len(addedIDs)
			_ = config.Save(e.cfgPath, e.cfg)
		}
		e.mu.Unlock()
		e.setAutoSetup("scanning", 40, fmt.Sprintf("Found and added %d active fan(s).", len(addedIDs)))

		// 4. Sequentially calibrate newly added (or uncalibrated) fans
		if calibrate {
			e.mu.RLock()
			var toCal []string
			for _, f := range e.cfg.Fans {
				if f.Enabled && (f.StartPWM == 0 || f.StopPWM == 0) {
					toCal = append(toCal, f.ID)
				}
			}
			e.mu.RUnlock()

			for i, fid := range toCal {
				pct := 40 + (40*(i+1))/maxInt(1, len(toCal))
				e.setAutoSetup("calibrating", pct, fmt.Sprintf("Calibrating fan %s (%d/%d)...", fid, i+1, len(toCal)))
				if err := e.StartCalibrate(fid); err != nil {
					e.setAutoSetup("calibrating", pct, fmt.Sprintf("Skipped calibration for %s: %v", fid, err))
					continue
				}
				for {
					time.Sleep(2 * time.Second)
					e.mu.RLock()
					still := e.calibrate != nil && e.calibrate.Active
					e.mu.RUnlock()
					if !still {
						break
					}
				}
			}
		}

		// 5. Generate safe default curves using host CPU sensor (and VM GPU if connected)
		e.setAutoSetup("generating-curves", 88, "Generating default cooling curves...")
		curvesCreated := 0
		profilesCreated := 0
		e.mu.Lock()
		var cpuRef *config.SensorRef
		for _, t := range snap.Temps {
			ld := strings.ToLower(t.Driver)
			ll := strings.ToLower(t.Label)
			if ld == "k10temp" && (strings.Contains(ll, "tctl") || strings.Contains(ll, "tdie")) {
				r := config.SensorRef{Source: "host", SensorID: t.ID}
				cpuRef = &r
				break
			}
			if ld == "coretemp" && strings.Contains(ll, "package") {
				r := config.SensorRef{Source: "host", SensorID: t.ID}
				cpuRef = &r
				break
			}
		}
		if cpuRef == nil {
			for _, t := range snap.Temps {
				if t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower" {
					cpuRef = &config.SensorRef{Source: "host", SensorID: t.ID}
					break
				}
			}
		}
		if cpuRef == nil && len(snap.Temps) > 0 {
			r := config.SensorRef{Source: "host", SensorID: snap.Temps[0].ID}
			cpuRef = &r
		}

		floor := 20
		for _, f := range e.cfg.Fans {
			if f.StopPWM > floor && f.StopPWM < 60 {
				floor = f.StopPWM
			}
		}

		if cpuRef != nil && !hasCurveID(e.cfg.Curves, "auto-host-cpu") {
			e.cfg.Curves = append(e.cfg.Curves, config.CurveConfig{
				ID:            "auto-host-cpu",
				Name:          "CPU Auto Curve",
				CombineMode:   "max",
				Sources:       []config.SensorRef{*cpuRef},
				HysteresisC:   2.0,
				RampUpPctPerS: 15,
				RampDnPctPerS: 5,
				Points: []config.CurvePoint{
					{TempC: 35, PWM: floor},
					{TempC: 55, PWM: maxInt(floor+15, 40)},
					{TempC: 70, PWM: 68},
					{TempC: 82, PWM: 100},
				},
			})
			curvesCreated++
		}

		var vmRefs []config.SensorRef
		if cpuRef != nil {
			vmRefs = append(vmRefs, *cpuRef)
		}
		for _, vm := range e.vms {
			for _, s := range vm.Sensors {
				if strings.Contains(strings.ToLower(s.ID), "gpu_edge") || strings.Contains(strings.ToLower(s.ID), "gpu") {
					vmRefs = append(vmRefs, config.SensorRef{Source: "vm:" + vm.VMName, SensorID: s.ID})
					break
				}
			}
		}
		if len(vmRefs) > 1 && !hasCurveID(e.cfg.Curves, "auto-vm-host") {
			e.cfg.Curves = append(e.cfg.Curves, config.CurveConfig{
				ID:            "auto-vm-host",
				Name:          "VM + Host Auto Curve",
				CombineMode:   "max",
				Sources:       vmRefs,
				HysteresisC:   2.0,
				RampUpPctPerS: 15,
				RampDnPctPerS: 5,
				Points: []config.CurvePoint{
					{TempC: 35, PWM: floor},
					{TempC: 55, PWM: maxInt(floor+20, 45)},
					{TempC: 72, PWM: 75},
					{TempC: 84, PWM: 100},
				},
			})
			curvesCreated++
		}

		// Assign auto-host-cpu to newly added fans
		for i := range e.cfg.Fans {
			for _, id := range addedIDs {
				if e.cfg.Fans[i].ID == id && (e.cfg.Fans[i].CurveID == "" || e.cfg.Fans[i].CurveID == "default-quiet") {
					if hasCurveID(e.cfg.Curves, "auto-host-cpu") {
						e.cfg.Fans[i].CurveID = "auto-host-cpu"
					}
				}
			}
		}

		// 6. Ensure base profiles exist without wiping user profiles
		if !hasProfileID(e.cfg.Profiles, "bios-auto") {
			e.cfg.Profiles = append(e.cfg.Profiles, config.ProfileConfig{ID: "bios-auto", Name: "BIOS Auto", Mode: config.ModeBIOS})
			profilesCreated++
		}
		if !hasProfileID(e.cfg.Profiles, "host-balanced") {
			fc := map[string]string{}
			for _, f := range e.cfg.Fans {
				fc[f.ID] = "auto-host-cpu"
			}
			e.cfg.Profiles = append(e.cfg.Profiles, config.ProfileConfig{ID: "host-balanced", Name: "Host Balanced (Auto)", Mode: config.ModeHost, FanCurves: fc})
			profilesCreated++
		}
		if len(vmRefs) > 1 && !hasProfileID(e.cfg.Profiles, "vm-gaming") {
			fc := map[string]string{}
			for _, f := range e.cfg.Fans {
				fc[f.ID] = "auto-vm-host"
			}
			e.cfg.Profiles = append(e.cfg.Profiles, config.ProfileConfig{ID: "vm-gaming", Name: "VM+Host Auto", Mode: config.ModeVMAssisted, FanCurves: fc})
			profilesCreated++
		}

		_ = config.Save(e.cfgPath, e.cfg)
		if e.autoSetup != nil {
			e.autoSetup.CurvesCreated = curvesCreated
			e.autoSetup.ProfilesCreated = profilesCreated
		}
		e.mu.Unlock()

		e.setAutoSetup("done", 100, fmt.Sprintf("Auto-Setup complete: %d fan(s) added, %d curve(s), %d profile(s) created.", len(addedIDs), curvesCreated, profilesCreated))
	}()

	return nil
}

func hasCurveID(list []config.CurveConfig, id string) bool {
	for _, c := range list {
		if c.ID == id {
			return true
		}
	}
	return false
}

func hasProfileID(list []config.ProfileConfig, id string) bool {
	for _, p := range list {
		if p.ID == id {
			return true
		}
	}
	return false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}
