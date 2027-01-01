// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"context"
	"errors"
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
	Active        bool     `json:"active"`
	Step          string   `json:"step"`
	ProgressPct   int      `json:"progress_pct"`
	Message       string   `json:"message"`
	Log           []string `json:"log"`
	FansAdded     int      `json:"fans_added"`
	CurvesCreated int      `json:"curves_created"`
	Error         string   `json:"error,omitempty"`
	Done          bool     `json:"done"`
	Stopped       bool     `json:"stopped,omitempty"`
	// Results has one line per fan measured in this run.
	Results []FanResult `json:"results,omitempty"`
}

// FanResult says how the measurement of one fan went.
type FanResult struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// AutoSetupOptions chooses what the wizard does beyond detecting new fans.
type AutoSetupOptions struct {
	InstallDrivers bool `json:"install_drivers"`
	Calibrate      bool `json:"calibrate"`
	// Recalibrate measures every fan again, not only the ones never measured.
	Recalibrate bool `json:"recalibrate"`
	// Preset, if set, leaves every fan on the automatic curves of that behaviour.
	Preset string `json:"preset"`
	// ResetLimits also forgets hand set minimum, maximum and fixed speeds, and
	// tunes every behaviour to this machine, not only Preset.
	ResetLimits bool `json:"reset_limits"`
	// Declared means the user said what each connector cools: Pumps and
	// CPUFans list them ("driver-pwmN"), every other one is an ordinary fan.
	Declared bool     `json:"declared"`
	Pumps    []string `json:"pumps"`
	CPUFans  []string `json:"cpu_fans"`
	// Gentle measures without stopping any fan: nobody has said yet which
	// one is a pump.
	Gentle bool `json:"-"`
}

func (e *Engine) AutoSetupStatus() *AutoSetupState {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.autoSetup == nil {
		return nil
	}
	cp := *e.autoSetup
	cp.Log = append([]string(nil), e.autoSetup.Log...)
	cp.Results = append([]FanResult(nil), e.autoSetup.Results...)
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

// StopAutoSetup ends the wizard: the fan being measured keeps its previous
// calibration and no behaviour is applied.
func (e *Engine) StopAutoSetup() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.autoSetup == nil || !e.autoSetup.Active {
		return
	}
	e.autoSetup.Stopped = true
	e.cancelCalibrateLocked(errors.New("stopped by user"))
}

// StartAutoSetup detects, calibrates and configures everything:
// drivers -> connected channels -> calibration -> curves and behaviour.
func (e *Engine) StartAutoSetup(o AutoSetupOptions) error {
	if _, ok := presets[o.Preset]; !ok && o.Preset != "" {
		return fmt.Errorf("unknown behaviour %q", o.Preset)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.autoSetup != nil && e.autoSetup.Active {
		return fmt.Errorf("auto-setup is already running")
	}
	if e.calibrate != nil && e.calibrate.Active {
		return fmt.Errorf("a calibration is running")
	}
	if (e.loadTest != nil && e.loadTest.Active) || (e.influence != nil && e.influence.Active) {
		return fmt.Errorf("a load test is running")
	}
	// On a new installation, with nobody having said what each connector
	// cools (the API), no fan is stopped to measure it.
	o.Gentle = !e.cfg.SetupDone && !o.Declared
	e.autoSetup = &AutoSetupState{Active: true, Step: "diagnosing", ProgressPct: 2, Log: []string{}}
	go e.runAutoSetup(o)
	return nil
}

func (e *Engine) finishAutoSetup(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.autoSetup.Active, e.autoSetup.Done = false, true
	if err == nil && !e.autoSetup.Stopped && !e.closed && !e.cfg.SetupDone {
		e.cfg.SetupDone = true
		_ = config.Save(e.cfgPath, e.cfg)
	}
	if e.cfg.FirstSetup && !e.closed { // interrupted by a restart: run again
		e.cfg.FirstSetup = false
		_ = config.Save(e.cfgPath, e.cfg)
	}
	if err != nil {
		e.autoSetup.Error, e.autoSetup.Step, e.autoSetup.Message = err.Error(), "error", err.Error()
		e.autoSetup.Log = append(e.autoSetup.Log, "ERROR: "+err.Error())
	}
}

// halted reports that the user stopped the wizard or chose BIOS mode meanwhile.
func (e *Engine) halted() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.autoSetup.Stopped || e.closed || e.cfg.Mode == config.ModeBIOS
}

func (e *Engine) addResult(id string, ok bool, detail string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := FanResult{ID: id, Name: id, OK: ok, Detail: detail}
	for _, f := range e.cfg.Fans {
		if f.ID == id {
			r.Name, r.Kind = f.Name, f.Kind
		}
	}
	e.autoSetup.Results = append(e.autoSetup.Results, r)
}

func (e *Engine) runAutoSetup(o AutoSetupOptions) {
	rep := autosetup.Diagnose(e.hw)
	e.setAutoSetup("diagnosing", 5, fmt.Sprintf("%s %s (kernel %s): %d temperatures, %d PWM", rep.BoardVendor, rep.BoardName, rep.Kernel, rep.TempCount, rep.PWMCount))
	if o.InstallDrivers {
		if err := autosetup.Provision(context.Background(), e.hw, func(m string) { e.setAutoSetup("drivers", 10, m) }); err != nil {
			e.setAutoSetup("drivers", 12, "Drivers: "+err.Error())
		}
	}

	// Detection and calibration need control; BIOS mode would refuse to write.
	e.mu.Lock()
	previous := e.cfg.Mode
	e.cfg.Mode = config.ModeAuto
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
	if o.Declared {
		e.declare(o)
	}
	curves := e.defaultCurves(added)

	if o.Calibrate {
		e.mu.RLock()
		var todo []string
		for _, f := range e.cfg.Fans {
			if f.Enabled && (o.Recalibrate || len(f.RPMTable) == 0) {
				todo = append(todo, f.ID)
			}
		}
		e.mu.RUnlock()
		for i, id := range todo {
			if e.halted() {
				break
			}
			pct := 40 + 50*i/len(todo)
			e.setAutoSetup("calibrating", pct, fmt.Sprintf("Calibrating %s (%d of %d), a few minutes each", id, i+1, len(todo)))
			if err := e.startCalibrate(id, o.Gentle); err != nil {
				e.setAutoSetup("calibrating", pct, fmt.Sprintf("Skipped %s: %v", id, err))
				e.addResult(id, false, "Not measured: "+err.Error())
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
					if cal.Error == "" && o.ResetLimits {
						e.resetLimits(id)
					}
					if cal.Error == "" && o.Gentle {
						e.keepAboveMeasured(id)
					}
					e.addResult(id, cal.Error == "", result)
					break
				}
			}
		}
	}

	e.mu.Lock()
	e.autoSetup.CurvesCreated = curves
	configured := len(e.cfg.Fans)
	e.mu.Unlock()
	if e.halted() {
		e.mu.Lock()
		e.autoSetup.Stopped = true
		chosenBIOS := e.cfg.Mode == config.ModeBIOS
		e.mu.Unlock()
		if !chosenBIOS {
			restoreMode()
		}
		e.setAutoSetup("done", 100, "Stopped")
		e.finishAutoSetup(nil)
		return
	}
	switch {
	case configured == 0:
		restoreMode()
	default:
		if err := e.SetMode(config.ModeAuto); err != nil {
			e.finishAutoSetup(err)
			return
		}
		if o.Recalibrate && o.Preset != "" {
			e.tune(o)
		}
		// The setup repeated in full makes the three behaviours anew.
		if o.ResetLimits {
			if snap, err := e.hw.Discover(); err == nil {
				e.mu.Lock()
				e.buildProfileCurves(snap, true)
				e.mu.Unlock()
			}
		}
		preset := o.Preset
		if preset == "" && len(added) > 0 && e.Config().Preset != "custom" {
			preset = "balanced"
		}
		if preset != "" {
			if err := e.ApplyPreset(preset); err != nil {
				e.finishAutoSetup(err)
				return
			}
		}
	}
	e.setAutoSetup("done", 100, fmt.Sprintf("Done: %d fan(s) added, %d curve(s)", len(added), curves))
	e.finishAutoSetup(nil)
}

// resetLimits returns one freshly measured fan to the values that follow from
// the measurement.
func (e *Engine) resetLimits(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.cfg.Fans {
		if f := &e.cfg.Fans[i]; f.ID == id {
			f.MinPWM, f.MaxPWM, f.Mode = 0, 100, "curve"
			if calib.NeverStops(f.Kind) {
				f.MinPWM = calib.PumpDefaultMin
			}
		}
	}
	_ = config.Save(e.cfgPath, e.cfg)
}

// declare applies what the user said about each connector. A fan whose kind
// changes loses its measurements: they were taken under other rules.
func (e *Engine) declare(o AutoSetupOptions) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.cfg.Fans {
		f := &e.cfg.Fans[i]
		ref := fmt.Sprintf("%s-pwm%d", f.Driver, f.PWMChannel)
		kind, name := calib.KindFan, fmt.Sprintf("Fan %d", f.PWMChannel)
		switch {
		case slices.Contains(o.Pumps, ref):
			kind, name = calib.KindPump, "AIO pump"
		case slices.Contains(o.CPUFans, ref):
			kind, name = calib.KindCPU, "CPU fan"
		}
		if f.Kind == kind {
			continue
		}
		// Names typed by the user stay.
		if f.Name == "" || f.Name == "AIO pump" || f.Name == "CPU fan" || f.Name == fmt.Sprintf("Fan %d", f.PWMChannel) {
			f.Name = name
		}
		f.Kind, f.RPMTable, f.Calibration = kind, nil, ""
		f.StartPWM, f.StopPWM, f.EffMinPWM, f.EffMaxPWM, f.LearnedFloor = 0, 0, 0, 100, 0
		delete(e.floors, f.ID)
		f.MinPWM = 0
		if calib.NeverStops(kind) {
			f.MinPWM, f.ManualPWM = calib.PumpDefaultMin, max(f.ManualPWM, calib.PumpDefaultMin)
		}
	}
	_ = config.Save(e.cfgPath, e.cfg)
}

// keepAboveMeasured gives an ordinary fan measured without stopping it the
// lowest duty that was tried as its minimum.
func (e *Engine) keepAboveMeasured(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.cfg.Fans {
		if f := &e.cfg.Fans[i]; f.ID == id && !calib.NeverStops(f.Kind) {
			f.MinPWM = max(f.MinPWM, calib.PumpFloor)
		}
	}
	_ = config.Save(e.cfgPath, e.cfg)
}

// tune watches the temperatures for a while and adapts the behaviours to the
// temperature this machine rests at.
func (e *Engine) tune(o AutoSetupOptions) {
	e.setAutoSetup("tuning", 92, "Measuring the resting temperature")
	var seen []float64
	for range 10 {
		if e.halted() {
			return
		}
		e.wait(2 * time.Second)
		if t, ok := e.hottest(); ok {
			seen = append(seen, t)
		}
	}
	if len(seen) == 0 {
		return
	}
	slices.Sort(seen)
	resting := seen[len(seen)/2]
	e.mu.Lock()
	knees := map[string]float64{}
	for name, k := range e.cfg.Knees {
		knees[name] = k
	}
	for name, p := range presets {
		if o.ResetLimits || name == o.Preset {
			knees[name] = kneeFor(p, resting)
		}
	}
	e.cfg.Knees = knees
	_ = config.Save(e.cfgPath, e.cfg)
	e.mu.Unlock()
	e.setAutoSetup("tuning", 95, fmt.Sprintf("Resting temperature %.0f C", resting))
}

// hottest is the highest CPU or virtual machine GPU temperature right now.
func (e *Engine) hottest() (float64, bool) {
	top := 0.0
	if snap, err := e.hw.Discover(); err == nil {
		for _, t := range snap.Temps {
			if t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower" {
				top = max(top, t.TempC)
			}
		}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, vm := range e.lastStatus.VMs {
		for _, g := range vm.GPUs {
			top = max(top, g.TempEdgeC)
		}
	}
	return top, top > 0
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
		if e.halted() {
			break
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

// defaultCurves makes the curves of every behaviour and puts each new fan on
// the current one's, or on Balanced.
func (e *Engine) defaultCurves(added []string) (created int) {
	snap, err := e.hw.Discover()
	if err != nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	before := len(e.cfg.Curves)
	e.buildProfileCurves(snap, false)
	created = len(e.cfg.Curves) - before
	name := e.cfg.Preset
	if _, ok := presets[name]; !ok {
		name = "balanced"
	}
	for i := range e.cfg.Fans {
		if f := &e.cfg.Fans[i]; slices.Contains(added, f.ID) {
			followBehaviour(e.cfg, f, name)
		}
	}
	if e.cfg.Preset == "custom" {
		detachProfileCurves(e.cfg)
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

func hasCurveID(list []config.CurveConfig, id string) bool {
	for _, c := range list {
		if c.ID == id {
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
