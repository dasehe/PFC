// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/autosetup"
	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/hwmon"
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

// StartAutoSetup detects, calibrates and configures everything:
// drivers -> connected channels -> calibration -> curves and profiles.
func (e *Engine) StartAutoSetup(installDrivers, calibrate bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.autoSetup != nil && e.autoSetup.Active {
		return fmt.Errorf("auto-setup is already running")
	}
	if e.calibrate != nil && e.calibrate.Active {
		return fmt.Errorf("a calibration is running")
	}
	e.autoSetup = &AutoSetupState{Active: true, Step: "diagnosing", ProgressPct: 2, Log: []string{}}
	go e.runAutoSetup(installDrivers, calibrate)
	return nil
}

func (e *Engine) finishAutoSetup(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.autoSetup.Active, e.autoSetup.Done = false, true
	if err != nil {
		e.autoSetup.Error, e.autoSetup.Step, e.autoSetup.Message = err.Error(), "error", err.Error()
		e.autoSetup.Log = append(e.autoSetup.Log, "ERROR: "+err.Error())
	}
}

func (e *Engine) runAutoSetup(installDrivers, calibrate bool) {
	rep := autosetup.Diagnose(e.hw)
	e.setAutoSetup("diagnosing", 5, fmt.Sprintf("%s %s (kernel %s): %d temperatures, %d PWM", rep.BoardVendor, rep.BoardName, rep.Kernel, rep.TempCount, rep.PWMCount))
	if installDrivers {
		if err := autosetup.Provision(context.Background(), e.hw, func(m string) { e.setAutoSetup("drivers", 10, m) }); err != nil {
			e.setAutoSetup("drivers", 12, "Drivers: "+err.Error())
		}
	}

	// Detection and calibration need control; BIOS mode would refuse to write.
	e.mu.Lock()
	previous := e.cfg.Mode
	if previous == config.ModeBIOS {
		e.cfg.Mode = config.ModeHost
	}
	e.mu.Unlock()
	restoreMode := func() {
		if previous == config.ModeBIOS {
			_ = e.SetMode(config.ModeBIOS)
		}
	}

	added, err := e.detectFans()
	if err != nil {
		restoreMode()
		e.finishAutoSetup(err)
		return
	}
	curves := e.defaultCurves(added)

	if calibrate {
		e.mu.RLock()
		var todo []string
		for _, f := range e.cfg.Fans {
			if f.Enabled && len(f.RPMTable) == 0 {
				todo = append(todo, f.ID)
			}
		}
		e.mu.RUnlock()
		for i, id := range todo {
			pct := 40 + 50*i/len(todo)
			e.setAutoSetup("calibrating", pct, fmt.Sprintf("Calibrating %s (%d of %d), a few minutes each", id, i+1, len(todo)))
			if err := e.StartCalibrate(id); err != nil {
				e.setAutoSetup("calibrating", pct, fmt.Sprintf("Skipped %s: %v", id, err))
				continue
			}
			for {
				time.Sleep(time.Second)
				e.mu.RLock()
				cal := *e.calibrate
				e.mu.RUnlock()
				e.mu.Lock()
				e.autoSetup.ProgressPct = pct + cal.Progress*50/len(todo)/100
				e.mu.Unlock()
				if cal.Done {
					result := cal.Summary
					if cal.Error != "" {
						result = "aborted: " + cal.Error
					}
					e.setAutoSetup("calibrating", e.AutoSetupStatus().ProgressPct, id+": "+result)
					break
				}
			}
		}
	}

	e.mu.Lock()
	profiles := e.defaultProfiles()
	vm := hasCurveID(e.cfg.Curves, "auto-vm-host")
	e.autoSetup.CurvesCreated, e.autoSetup.ProfilesCreated = curves, profiles
	e.mu.Unlock()
	final := "host-auto"
	if vm {
		final = "vm-auto"
	}
	if previous == config.ModeBIOS && len(added) == 0 {
		restoreMode()
	} else if err := e.ActivateProfile(final); err != nil {
		e.finishAutoSetup(err)
		return
	}
	e.setAutoSetup("done", 100, fmt.Sprintf("Done: %d fan(s) added, %d curve(s), %d profile(s)", len(added), curves, profiles))
	e.finishAutoSetup(nil)
}

// detectFans adds every channel with something spinning on it.
func (e *Engine) detectFans() ([]string, error) {
	snap, err := e.hw.Discover()
	if err != nil {
		return nil, err
	}
	rpmNow := func(ch hwmon.FanChannel) int {
		if s, err := e.hw.Discover(); err == nil {
			for _, f := range s.Fans {
				if f.Driver == ch.Driver && f.DevicePath == ch.DevicePath && f.PWMChannel == ch.PWMChannel {
					return f.RPM
				}
			}
		}
		return 0
	}
	var added []string
	for i, ch := range snap.Fans {
		if ch.PWMChannel <= 0 {
			continue
		}
		e.mu.RLock()
		exists := false
		for _, f := range e.cfg.Fans {
			exists = exists || (f.Driver == ch.Driver && f.DevicePath == ch.DevicePath && f.PWMChannel == ch.PWMChannel)
		}
		e.mu.RUnlock()
		if exists {
			continue
		}
		e.setAutoSetup("detecting", 15+20*i/len(snap.Fans), fmt.Sprintf("Testing %s channel %d", ch.Driver, ch.PWMChannel))
		if err := e.hw.SetPWMPercent(ch.Driver, ch.DevicePath, ch.PWMChannel, 100); err != nil {
			e.setAutoSetup("detecting", 20, fmt.Sprintf("%s channel %d cannot be written: %v", ch.Driver, ch.PWMChannel, err))
			continue
		}
		e.wait(5 * time.Second)
		full := rpmNow(ch)
		_ = e.hw.RestoreBIOS(ch.Driver, ch.DevicePath, ch.PWMChannel)
		if full <= 0 {
			e.setAutoSetup("detecting", 20, fmt.Sprintf("%s channel %d: nothing connected", ch.Driver, ch.PWMChannel))
			continue
		}
		// Remember the BIOS duty before deciding what this is.
		_ = e.hw.SetPWMPercent(ch.Driver, ch.DevicePath, ch.PWMChannel, 100)
		duty, known := e.hw.OriginalDuty(ch.Driver, ch.DevicePath, ch.PWMChannel)
		gpu := ch.Driver == "nouveau" || ch.Driver == "amdgpu"
		fan := config.FanConfig{
			ID: fmt.Sprintf("%s-pwm%d", ch.Driver, ch.PWMChannel), Name: fmt.Sprintf("Fan %d", ch.PWMChannel),
			Driver: ch.Driver, DevicePath: ch.DevicePath, PWMChannel: ch.PWMChannel, FanChannel: ch.FanChannel,
			Mode: "curve", Kind: calib.KindFan, MinPWM: 0, MaxPWM: 100, ManualPWM: 50, Enabled: true,
		}
		if gpu {
			fan.Name = "GPU fan (" + ch.Driver + ")"
		}
		if LooksLikePump(ch.Label, duty, known, full) && !gpu {
			fan.Kind, fan.Name, fan.MinPWM, fan.ManualPWM = calib.KindPump, "AIO pump", calib.PumpDefaultMin, calib.PumpDefaultMin
			e.setAutoSetup("detecting", 25, fmt.Sprintf("%s channel %d treated as a pump: never stopped", ch.Driver, ch.PWMChannel))
		}
		e.mu.Lock()
		e.cfg.Fans = append(e.cfg.Fans, fan)
		_ = config.Save(e.cfgPath, e.cfg)
		e.autoSetup.FansAdded++
		e.mu.Unlock()
		added = append(added, fan.ID)
	}
	return added, nil
}

// LooksLikePump is deliberately cautious: boards run pump headers flat out,
// and treating a fan as a pump only costs a little noise.
func LooksLikePump(label string, biosDuty int, known bool, fullRPM int) bool {
	l := strings.ToLower(label)
	if strings.Contains(l, "pump") || strings.Contains(l, "aio") {
		return true
	}
	return known && biosDuty >= 98 && fullRPM >= 1800
}

// defaultCurves creates the quiet curves and assigns one to each new fan.
func (e *Engine) defaultCurves(added []string) (created int) {
	snap, err := e.hw.Discover()
	if err != nil {
		return 0
	}
	cpu := ""
	for _, t := range snap.Temps {
		if (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && (cpu == "" || t.Channel == 1) {
			cpu = t.ID
			if t.Channel == 1 {
				break
			}
		}
	}
	if cpu == "" && len(snap.Temps) > 0 {
		cpu = snap.Temps[0].ID
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	add := func(id, name string, sources []config.SensorRef, points ...config.CurvePoint) {
		if len(sources) == 0 || hasCurveID(e.cfg.Curves, id) {
			return
		}
		e.cfg.Curves = append(e.cfg.Curves, config.CurveConfig{ID: id, Name: name, CombineMode: "max", Sources: sources,
			HysteresisC: 3, RampUpPctPerS: 10, RampDnPctPerS: 3, ResponseS: presets["balanced"].responseS, Points: points})
		created++
	}
	var host []config.SensorRef
	if cpu != "" {
		host = []config.SensorRef{{Source: "host", SensorID: cpu}}
	}
	p := func(t float64, pwm int) config.CurvePoint { return config.CurvePoint{TempC: t, PWM: pwm} }
	add("auto-host-cpu", "Quiet (CPU)", host, p(45, 25), p(60, 35), p(72, 60), p(82, 100))
	add("auto-pump", "Pump (quiet)", host, p(60, 35), p(70, 50), p(80, 100))
	guest := append([]config.SensorRef(nil), host...)
	for _, vm := range e.vms {
		for _, s := range vm.Sensors {
			if strings.HasPrefix(s.ID, "gpu_edge") {
				guest = append(guest, config.SensorRef{Source: "vm:" + vm.VMName, SensorID: s.ID})
			}
		}
	}
	if len(guest) > len(host) {
		add("auto-vm-host", "Quiet (CPU + VM GPU)", guest, p(45, 25), p(60, 35), p(72, 65), p(82, 100))
	}
	for i := range e.cfg.Fans {
		f := &e.cfg.Fans[i]
		if !slices.Contains(added, f.ID) {
			continue
		}
		switch {
		case f.Kind == calib.KindPump:
			f.CurveID = "auto-pump"
		case f.Driver == "nouveau" || f.Driver == "amdgpu":
			for _, t := range snap.Temps {
				if t.DevicePath == f.DevicePath {
					id := "auto-gpu-" + f.Driver
					add(id, "Quiet ("+f.Driver+" GPU)", []config.SensorRef{{Source: "host", SensorID: t.ID}}, p(45, 20), p(65, 35), p(75, 65), p(85, 100))
					f.CurveID = id
					break
				}
			}
		}
		if f.CurveID == "" {
			f.CurveID = "auto-host-cpu"
		}
	}
	// Unwired Super I/O inputs only add noise to the dashboard; they can be shown again.
	for _, t := range snap.Temps {
		if (t.TempC <= 0 || strings.HasPrefix(t.Label, "AUXTIN")) && !slices.Contains(e.cfg.UIPrefs.HiddenSensors, t.ID) {
			e.cfg.UIPrefs.HiddenSensors = append(e.cfg.UIPrefs.HiddenSensors, t.ID)
		}
	}
	_ = config.Save(e.cfgPath, e.cfg)
	return created
}

// defaultProfiles (re)builds the Host and VM+Host profiles. Callers hold e.mu.
func (e *Engine) defaultProfiles() (created int) {
	build := func(id, name string, mode config.Mode, shared string) {
		if hasProfileID(e.cfg.Profiles, id) {
			return
		}
		curves := map[string]string{}
		for _, f := range e.cfg.Fans {
			curves[f.ID] = f.CurveID
			if shared != "" && f.CurveID == "auto-host-cpu" {
				curves[f.ID] = shared
			}
		}
		e.cfg.Profiles = append(e.cfg.Profiles, config.ProfileConfig{ID: id, Name: name, Mode: mode, FanCurves: curves})
		created++
	}
	build("host-auto", "Host (auto)", config.ModeHost, "")
	if hasCurveID(e.cfg.Curves, "auto-vm-host") {
		build("vm-auto", "VM+Host (auto)", config.ModeVMAssisted, "auto-vm-host")
	}
	return created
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

// wait sleeps, or lets tests drive time.
func (e *Engine) wait(d time.Duration) {
	if e.calSleep != nil {
		e.calSleep(context.Background(), d)
		return
	}
	time.Sleep(d)
}
