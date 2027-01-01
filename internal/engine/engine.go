// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/history"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/sessions"
	"github.com/dasehe/pfc/internal/telemetry"
)

// VMSensor represents a single temperature metric reported by a VM agent.
type VMSensor struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	TempC float64 `json:"temp_c"`
}

// VMTelemetry represents the latest heartbeat from a VM agent.
type VMTelemetry struct {
	VMName    string              `json:"vm_name"`
	OS        string              `json:"os"`
	Arch      string              `json:"arch,omitempty"`
	Version   string              `json:"version,omitempty"`
	Sensors   []VMSensor          `json:"sensors"`
	GPUs      []telemetry.GPUInfo `json:"gpus,omitempty"`
	CPUPct    *int                `json:"cpu_pct,omitempty"` // processor load inside the guest
	UpdatedAt time.Time           `json:"updated_at"`
	ExpiresAt time.Time           `json:"expires_at"`
}

type fanRuntimeState struct {
	lastCurveID    string
	lastTargetPWM  float64
	lastTempC      float64
	currentPWM     int
	kickstartUntil time.Time
	kickTried      bool
	seenRPM        bool
	stalls         int
	hasState       bool
	smoothC        float64
	risingS        float64 // how long the reading has been far above smoothC
	smoothed       bool
	turningAt      int // duty it was last seen turning at; 0 if not driven
}

// CalibrateState tracks an active Start/Stop PWM calibration run.
type CalibrateState struct {
	Active     bool   `json:"active"`
	FanID      string `json:"fan_id"`
	Phase      string `json:"phase"`
	CurrentPWM int    `json:"current_pwm"`
	CurrentRPM int    `json:"current_rpm"`
	StopPWM    int    `json:"stop_pwm"`
	StartPWM   int    `json:"start_pwm"`
	MinRPM     int    `json:"min_rpm,omitempty"`
	StartRPM   int    `json:"start_rpm,omitempty"`
	MaxRPM     int    `json:"max_rpm,omitempty"`
	EffMinPWM  int    `json:"eff_min_pwm,omitempty"`
	EffMaxPWM  int    `json:"eff_max_pwm,omitempty"`
	Done       bool   `json:"done"`
	Error      string `json:"error,omitempty"`

	Progress  int           `json:"progress_pct"`
	Kind      string        `json:"kind,omitempty"`
	Summary   string        `json:"summary,omitempty"`
	ErrorPct  float64       `json:"error_pct"`
	NoisyTach bool          `json:"noisy_tach,omitempty"`
	Table     []calib.Point `json:"table,omitempty"`
}

// FanStatus summarizes live state for a configured fan.
type FanStatus struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	RPM         int      `json:"rpm"`
	TargetPWM   int      `json:"target_pwm"`
	CurveID     string   `json:"curve_id"`
	SourceTempC *float64 `json:"source_temp_c,omitempty"`
	SourceLabel string   `json:"source_label,omitempty"`
	LastError   string   `json:"last_error,omitempty"`
}

// IdentifyState tracks an active single-fan identification pulse.
type IdentifyState struct {
	Active      bool      `json:"active"`
	Driver      string    `json:"driver"`
	DevicePath  string    `json:"device_path"`
	PWMChannel  int       `json:"pwm_channel"`
	TestPWM     int       `json:"test_pwm"`
	BaselineRPM int       `json:"baseline_rpm"`
	CurrentRPM  int       `json:"current_rpm"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// GPUFanDirective is sent to a VM agent to control an onboard GPU fan.
type GPUFanDirective struct {
	Mode string `json:"mode"` // "auto" or "manual"
	PWM  int    `json:"pwm"`  // 0..100
}

// StatusSnapshot is returned by GET /api/v1/status.
type StatusSnapshot struct {
	Mode      config.Mode     `json:"mode"`
	Preset    string          `json:"preset"`
	FailSafe  bool            `json:"fail_safe"`
	Identify  *IdentifyState  `json:"identify,omitempty"`
	Calibrate *CalibrateState `json:"calibrate,omitempty"`
	// Airflow is the estimated case balance, when fans say which way they blow.
	Airflow   *Airflow               `json:"airflow,omitempty"`
	Temps     []hwmon.TempSensor     `json:"temps"`
	Fans      []FanStatus            `json:"fans"`
	VMs       map[string]VMTelemetry `json:"vms"`
	UpdatedAt time.Time              `json:"updated_at"`
}

const (
	maxTelemetryTTL     = 60 * time.Second
	maxVMs              = 32
	maxVMSensors        = 64
	maxVMGPUs           = 16
	failSafeHysteresisC = 3.0
	hotSensorMarginC    = 15.0
	calibrateMarginC    = 5.0
	learnMarginC        = 6.0 // below critical, learning gives way to full speed
	learnCoolC          = 7.0
	identifyMarginC     = 20.0 // closer to critical, identifying stops no fan
	kickDuration        = 3 * time.Second
	unmeasuredFloor     = 35 // lowest duty of a fan that was never calibrated
	maxKickAttempts     = 3
	stopMargin          = 5 // duty added above the measured stop and start points
	stallStep           = 3 // added to a fan's floor each time it stalls while driven
	maxStallFloor       = 50
)

// Engine executes fan curves, hysteresis, ramp smoothing, and VM TTL watchdog.
type Engine struct {
	mu         sync.RWMutex
	cfg        *config.Config
	cfgPath    string
	hw         *hwmon.Manager
	vms        map[string]VMTelemetry
	fanState   map[string]*fanRuntimeState
	gpuTargets map[string]GPUFanDirective // "vm:<vm>:<gpu_id>" -> directive
	identify   *IdentifyState
	calibrate  *CalibrateState
	autoSetup  *AutoSetupState
	loadTest   *LoadTest
	hostCPU    telemetry.CPUMeter
	hostLoad   *int // processor load of the host at the last tick
	influence  *Influence
	autotune   *AutoTune
	cleaning   *Cleaning
	sessions   *sessions.Store
	relief     bool                  // learning paused: the machine got hot
	floors     map[string]int        // minimum learned from stalls, also kept in the config
	burn       func(context.Context) // nil: load the processor
	lastSnap   *hwmon.Snapshot
	lastStatus StatusSnapshot
	lastStep   time.Time
	failSafe   bool
	maxTemp    float64
	calCancel  context.CancelCauseFunc
	closed     bool
	calSleep   func(context.Context, time.Duration) // tests only

	alerts  *alerts.Manager
	history *history.Store
	seenVMs map[string]bool
	// vmPower reports whether the hypervisor says a machine is running.
	vmPower func(name string) (running, known bool)
}

func New(cfg *config.Config, cfgPath string, hw *hwmon.Manager) *Engine {
	return &Engine{
		cfg:        cfg,
		cfgPath:    cfgPath,
		hw:         hw,
		vms:        map[string]VMTelemetry{},
		fanState:   map[string]*fanRuntimeState{},
		gpuTargets: map[string]GPUFanDirective{},
	}
}

// IngestTelemetry stores VM metrics with a TTL watchdog.
func (e *Engine) IngestTelemetry(vmName, osName, arch, version string, ttl time.Duration, sensors []VMSensor, gpus []telemetry.GPUInfo, now time.Time) {
	if ttl <= 0 {
		ttl = 10 * time.Second
	}
	if ttl > maxTelemetryTTL {
		ttl = maxTelemetryTTL
	}
	vmName = config.CleanName(vmName)
	if vmName == "" {
		return
	}
	osName, arch, version = config.CleanName(osName), config.CleanName(arch), config.CleanName(version)
	sensors, gpus = cleanTelemetry(sensors, gpus)
	e.mu.Lock()
	defer e.mu.Unlock()

	found := false
	for _, vm := range e.cfg.VMs {
		if vm.Name == vmName {
			found = true
			if !vm.Enabled {
				delete(e.vms, vmName)
				return
			}
			break
		}
	}
	if !found {
		if len(e.cfg.VMs) >= maxVMs {
			return
		}
		e.cfg.VMs = append(e.cfg.VMs, config.VMConfig{Name: vmName, OS: osName, Enabled: true})
		_ = config.Save(e.cfgPath, e.cfg)
	}

	e.vms[vmName] = VMTelemetry{
		VMName:    vmName,
		OS:        osName,
		Arch:      arch,
		Version:   version,
		Sensors:   sensors,
		GPUs:      gpus,
		UpdatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
}

// IngestLoad adds the processor load of the report just ingested.
func (e *Engine) IngestLoad(vm string, cpu *int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if x, ok := e.vms[config.CleanName(vm)]; ok && cpu != nil {
		v := min(max(*cpu, 0), 100)
		x.CPUPct = &v
		e.vms[x.VMName] = x
	}
}

// SetMode changes the active operating mode and persists it.
func (e *Engine) SetMode(mode config.Mode) error {
	mode, ok := config.ParseMode(mode)
	if !ok {
		return fmt.Errorf("%w: mode must be bios or auto", config.ErrInvalid)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Mode = mode
	if mode == config.ModeBIOS {
		e.cancelCalibrateLocked(errors.New("switched to BIOS mode"))
		e.cancelLoadTestLocked(errors.New("switched to BIOS mode"))
		e.cancelInfluenceLocked(errors.New("switched to BIOS mode"))
		e.cancelAutoTuneLocked(errors.New("switched to BIOS mode"))
		e.cancelCleaningLocked(errors.New("switched to BIOS mode"))
		for _, f := range e.cfg.Fans {
			_ = e.hw.RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel)
		}
	}
	return config.Save(e.cfgPath, e.cfg)
}

// SetupDone reports whether the All-in-one setup has been completed.
func (e *Engine) SetupDone() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.SetupDone
}

// MarkSetupDone takes a restored, already set up configuration as complete.
func (e *Engine) MarkSetupDone() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.SetupDone = true
	return config.Save(e.cfgPath, e.cfg)
}

// UpdateConfig validates, replaces the running config and persists it.
func (e *Engine) UpdateConfig(next *config.Config) error {
	config.Sanitize(next)
	config.Migrate(next)
	if err := config.Validate(next); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// Editing fans or curves by hand leaves the preset.
	if behaviour(next) != behaviour(e.cfg) {
		next.Preset, next.Custom = "custom", nil
		detachProfileCurves(next)
	} else {
		next.Preset, next.Custom = e.cfg.Preset, e.cfg.Custom
	}
	// Server and alert settings only change through their own endpoints.
	next.Server = e.cfg.Server
	next.Alerts = e.cfg.Alerts
	next.FirstSetup, next.Knees = e.cfg.FirstSetup, e.cfg.Knees
	next.SetupDone = e.cfg.SetupDone
	next.Profiles, next.ActiveProfile, next.Helps = e.cfg.Profiles, e.cfg.ActiveProfile, e.cfg.Helps
	// A curve a subprofile uses cannot go.
	has := func(curves []config.CurveConfig, id string) bool {
		return slices.ContainsFunc(curves, func(c config.CurveConfig) bool { return c.ID == id })
	}
	for _, p := range e.cfg.Profiles {
		for _, gr := range p.Groups {
			if gr.Mode == "curve" && has(e.cfg.Curves, gr.CurveID) && !has(next.Curves, gr.CurveID) {
				return fmt.Errorf("%w: the subprofile %q uses that curve", config.ErrInvalid, p.Name)
			}
		}
	}
	// Editing a profile must not forget the setup made by hand, kept aside.
	if e.cfg.ActiveProfile != "" && e.cfg.Preset == "custom" {
		next.Custom = e.cfg.Custom
	}
	if e.cfg.Preset == "custom" {
		followActiveProfile(next)
	} else if next.Preset == "custom" {
		next.ActiveProfile = "" // edited out of a behaviour: no profile is it
	}
	keepMeasurements(next.Fans, e.cfg.Fans)
	e.renameInHistoryLocked(next.Fans)
	for i := range next.VMs {
		for _, old := range e.cfg.VMs {
			if old.Name == next.VMs[i].Name {
				next.VMs[i].TokenHash = old.TokenHash
			}
		}
	}
	// Give back every channel that the new config no longer drives.
	for _, old := range e.cfg.Fans {
		if old.Enabled && !drives(next.Fans, old) {
			if e.calibrate != nil && e.calibrate.Active && e.calibrate.FanID == old.ID {
				e.cancelCalibrateLocked(errors.New("fan removed or disabled"))
			}
			_ = e.hw.RestoreBIOS(old.Driver, old.DevicePath, old.PWMChannel)
		}
	}
	e.cfg = next
	e.fanState = map[string]*fanRuntimeState{} // reset hysteresis/ramp so edited curves take effect immediately
	return config.Save(e.cfgPath, e.cfg)
}

func drives(fans []config.FanConfig, old config.FanConfig) bool {
	for _, f := range fans {
		if f.Enabled && f.Driver == old.Driver && f.DevicePath == old.DevicePath && f.PWMChannel == old.PWMChannel {
			return true
		}
	}
	return false
}

// UpdateAuthSettings safely updates ServerConfig auth fields and persists to disk.
func (e *Engine) UpdateAuthSettings(fn func(*config.ServerConfig) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := fn(&e.cfg.Server); err != nil {
		return err
	}
	return config.Save(e.cfgPath, e.cfg)
}

// GPUTargetsForVM returns the active GPU fan directives for a given VM.
func (e *Engine) GPUTargetsForVM(vmName string) map[string]GPUFanDirective {
	e.mu.RLock()
	defer e.mu.RUnlock()
	prefix := "vm:" + vmName + ":"
	out := map[string]GPUFanDirective{}
	for k, v := range e.gpuTargets {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			out[k[len(prefix):]] = v
		}
	}
	return out
}

// UpsertVM adds or updates a VM entry in config.
func (e *Engine) UpsertVM(vm config.VMConfig) error {
	vm.Name, vm.OS = config.CleanName(vm.Name), config.CleanName(vm.OS)
	vm.TokenHash = ""
	e.mu.Lock()
	defer e.mu.Unlock()
	if !vm.Enabled {
		delete(e.vms, vm.Name)
	}
	for i := range e.cfg.VMs {
		if e.cfg.VMs[i].Name == vm.Name {
			vm.TokenHash = e.cfg.VMs[i].TokenHash
			e.cfg.VMs[i] = vm
			return config.Save(e.cfgPath, e.cfg)
		}
	}
	e.cfg.VMs = append(e.cfg.VMs, vm)
	return config.Save(e.cfgPath, e.cfg)
}

// SetVMToken gives a VM its own telemetry token, creating the entry if needed.
func (e *Engine) SetVMToken(name, hash string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.cfg.VMs {
		if e.cfg.VMs[i].Name == name {
			e.cfg.VMs[i].TokenHash = hash
			return config.Save(e.cfgPath, e.cfg)
		}
	}
	if len(e.cfg.VMs) >= maxVMs {
		return fmt.Errorf("%w: too many VMs", config.ErrInvalid)
	}
	e.cfg.VMs = append(e.cfg.VMs, config.VMConfig{Name: name, Enabled: true, TokenHash: hash})
	return config.Save(e.cfgPath, e.cfg)
}

// RemoveVM deletes a VM from config and active telemetry.
func (e *Engine) RemoveVM(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.vms, name)
	filtered := make([]config.VMConfig, 0, len(e.cfg.VMs))
	for _, vm := range e.cfg.VMs {
		if vm.Name != name {
			filtered = append(filtered, vm)
		}
	}
	e.cfg.VMs = filtered
	return config.Save(e.cfgPath, e.cfg)
}

// SetGPUControl updates or creates a GPUControlConfig and persists it. With a
// curve given, that becomes the card's own curve and is the one it follows.
func (e *Engine) SetGPUControl(ctrl config.GPUControlConfig, own *config.CurveConfig) (config.GPUControlConfig, error) {
	ctrl.ID, ctrl.Name, ctrl.Mode, ctrl.CurveID = config.CleanName(ctrl.ID), config.CleanName(ctrl.Name), config.CleanName(ctrl.Mode), config.CleanName(ctrl.CurveID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if own != nil {
		c := *own
		c.ID, c.Name, c.Profile = "gpu-"+ctrl.ID, config.CleanName(ctrl.Name+" (own)"), ""
		c.Points = slices.Clone(c.Points)
		slices.SortFunc(c.Points, func(a, b config.CurvePoint) int { return cmp.Compare(a.TempC, b.TempC) })
		next := *e.cfg
		next.Curves = slices.Clone(e.cfg.Curves)
		if i := slices.IndexFunc(next.Curves, func(x config.CurveConfig) bool { return x.ID == c.ID }); i >= 0 {
			next.Curves[i] = c
		} else {
			next.Curves = append(next.Curves, c)
		}
		if err := config.Validate(&next); err != nil {
			return ctrl, err
		}
		e.cfg.Curves, ctrl.CurveID, ctrl.Mode = next.Curves, c.ID, "curve"
		e.fanState = map[string]*fanRuntimeState{}
	}
	found := false
	for i := range e.cfg.GPUControls {
		if e.cfg.GPUControls[i].ID == ctrl.ID {
			e.cfg.GPUControls[i] = ctrl
			found = true
			break
		}
	}
	if !found {
		e.cfg.GPUControls = append(e.cfg.GPUControls, ctrl)
	}
	return ctrl, config.Save(e.cfgPath, e.cfg)
}

func (e *Engine) Config() config.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg.Clone()
}

// ConfigPath returns the filesystem path where config.json is persisted.
func (e *Engine) ConfigPath() string {
	return e.cfgPath
}

func (e *Engine) Status() StatusSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lastStatus
}

// scaleEffectivePWM maps logical 0..100% onto hardware effective range [effMin..effMax]
// (e.g. nouveau Quadro K600 where 10% = min RPM and 40% = 100% max RPM).
func scaleEffectivePWM(logicalPct, effMin, effMax int) int {
	if effMax <= 0 {
		effMax = 100
	}
	if effMin < 0 {
		effMin = 0
	}
	if effMin == 0 && effMax == 100 {
		return logicalPct
	}
	if effMax <= effMin {
		return logicalPct
	}
	if logicalPct <= 0 {
		return effMin
	}
	if logicalPct >= 100 {
		return effMax
	}
	scaled := float64(effMin) + (float64(logicalPct)/100.0)*float64(effMax-effMin)
	return int(math.Round(scaled))
}

// StartIdentify pulses a single PWM channel at testPWM for duration while keeping other fans quiet.
func (e *Engine) StartIdentify(driver, devPath string, pwmChannel, testPWM int, duration time.Duration, now time.Time) {
	if duration <= 0 {
		duration = 10 * time.Second
	}
	if duration > time.Minute {
		duration = time.Minute
	}
	if testPWM < 0 {
		testPWM = 0
	}
	if testPWM > 100 {
		testPWM = 100
	}
	e.mu.Lock()
	if e.closed || e.cfg.Mode == config.ModeBIOS || e.measuringLocked() {
		e.mu.Unlock()
		return
	}
	baseRPM := 0
	if e.lastSnap != nil {
		for _, f := range e.lastSnap.Fans {
			if f.Driver == driver && f.DevicePath == devPath && f.PWMChannel == pwmChannel {
				baseRPM = f.RPM
				break
			}
		}
	}
	e.identify = &IdentifyState{
		Active:      true,
		Driver:      driver,
		DevicePath:  devPath,
		PWMChannel:  pwmChannel,
		TestPWM:     testPWM,
		BaselineRPM: baseRPM,
		CurrentRPM:  baseRPM,
		ExpiresAt:   now.Add(duration),
	}
	e.mu.Unlock()
	e.Step(now)
}

// StopIdentify cancels any active fan identification pulse.
func (e *Engine) StopIdentify() {
	e.mu.Lock()
	prev := e.identify
	e.identify = nil
	if prev != nil && !e.isConfiguredFanLocked(prev.Driver, prev.DevicePath, prev.PWMChannel) {
		_ = e.hw.RestoreBIOS(prev.Driver, prev.DevicePath, prev.PWMChannel)
	}
	e.mu.Unlock()
	e.Step(time.Now())
}

func (e *Engine) isConfiguredFanLocked(driver, devPath string, pwmCh int) bool {
	for _, f := range e.cfg.Fans {
		if f.Enabled && f.Driver == driver && f.DevicePath == devPath && f.PWMChannel == pwmCh {
			return true
		}
	}
	return false
}

// Step runs one control loop iteration.
func (e *Engine) Step(now time.Time) {
	snap, err := e.hw.Discover()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}

	dt := 1.0
	if !e.lastStep.IsZero() {
		dt = now.Sub(e.lastStep).Seconds()
		if dt <= 0 {
			dt = 0.1
		}
	}
	e.lastStep = now

	if err == nil {
		e.lastSnap = snap
	} else {
		e.lastSnap = &hwmon.Snapshot{} // never regulate on stale temperatures
	}

	// Prune expired VM telemetry.
	activeVMs := map[string]VMTelemetry{}
	for name, vm := range e.vms {
		if now.Before(vm.ExpiresAt) {
			activeVMs[name] = vm
		}
	}
	e.vms = activeVMs

	referencedHostSensors := map[string]bool{}
	curvesByID := map[string]config.CurveConfig{}
	for _, c := range e.cfg.Curves {
		curvesByID[c.ID] = c
	}
	for _, f := range e.cfg.Fans {
		if !f.Enabled {
			continue
		}
		if c, ok := curvesByID[f.CurveID]; ok {
			for _, src := range c.Sources {
				if src.Source == "host" {
					referencedHostSensors[src.SensorID] = true
				}
			}
		}
	}

	hostTemps := map[string]float64{}
	maxTemp := 0.0
	for _, t := range e.lastSnap.Temps {
		hostTemps[t.ID] = t.TempC
		isReliable := t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower" || t.Driver == "nvme"
		if referencedHostSensors[t.ID] || isReliable {
			maxTemp = max(maxTemp, emergencyTemp(t.ID, t.Label, t.TempC))
		}
	}
	if e.cfg.Mode != config.ModeBIOS {
		for _, vm := range activeVMs {
			for _, s := range vm.Sensors {
				maxTemp = max(maxTemp, emergencyTemp(s.ID, s.Label, s.TempC))
			}
		}
	}

	// Leaving the fail-safe needs a margin so it does not flap around the threshold.
	failSafe := maxTemp >= e.cfg.CriticalTempC || (e.failSafe && maxTemp > e.cfg.CriticalTempC-failSafeHysteresisC)
	bios := e.cfg.Mode == config.ModeBIOS
	if bios {
		// BIOS mode means the motherboard decides; PFC writes nothing.
		failSafe, e.identify = false, nil
		e.cancelCalibrateLocked(errors.New("switched to BIOS mode"))
		e.cancelLoadTestLocked(errors.New("switched to BIOS mode"))
		e.cancelInfluenceLocked(errors.New("switched to BIOS mode"))
		e.cancelAutoTuneLocked(errors.New("switched to BIOS mode"))
		e.cancelCleaningLocked(errors.New("switched to BIOS mode"))
	}
	e.failSafe = failSafe
	e.maxTemp = maxTemp
	if maxTemp >= e.cfg.CriticalTempC-calibrateMarginC {
		e.cancelCalibrateLocked(errors.New("temperature too high"))
	}

	if e.identify != nil && (!now.Before(e.identify.ExpiresAt) || failSafe) {
		prev := e.identify
		e.identify = nil
		if !e.isConfiguredFanLocked(prev.Driver, prev.DevicePath, prev.PWMChannel) {
			_ = e.hw.RestoreBIOS(prev.Driver, prev.DevicePath, prev.PWMChannel)
		}
	}

	rpmByFanID := map[string]int{}
	for _, f := range e.lastSnap.Fans {
		rpmByFanID[fmt.Sprintf("%s:%s:%d", f.Driver, f.DevicePath, f.PWMChannel)] = f.RPM
		if e.identify != nil && f.Driver == e.identify.Driver && f.DevicePath == e.identify.DevicePath && f.PWMChannel == e.identify.PWMChannel {
			e.identify.CurrentRPM = f.RPM
		}
	}

	// What the intakes must do to keep up with what is leaving right now.
	air, short := 0, false
	goal, steer := airflowGoals[e.cfg.AirflowGoal]
	if steer && !failSafe {
		measured := map[string]int{}
		for _, f := range e.cfg.Fans {
			measured[f.ID] = rpmByFanID[fmt.Sprintf("%s:%s:%d", f.Driver, f.DevicePath, f.PWMChannel)]
		}
		air, short = intakeFloor(e.cfg.Fans, measured, goal.ratio, e.cfg.IntakeLimit)
	}
	statuses := make([]FanStatus, 0, len(e.cfg.Fans))
	for _, fan := range e.cfg.Fans {
		fs := FanStatus{
			ID:      fan.ID,
			Name:    fan.Name,
			RPM:     e.saneRPM(fan, rpmByFanID[fmt.Sprintf("%s:%s:%d", fan.Driver, fan.DevicePath, fan.PWMChannel)]),
			CurveID: fan.CurveID,
		}
		if !fan.Enabled {
			statuses = append(statuses, fs)
			continue
		}

		if bios {
			fs.SourceLabel = "BIOS"
			if err := e.hw.RestoreBIOS(fan.Driver, fan.DevicePath, fan.PWMChannel); err != nil {
				fs.LastError = err.Error()
			}
			statuses = append(statuses, fs)
			continue
		}

		if e.calibrate != nil && e.calibrate.Active && e.calibrate.FanID == fan.ID && !failSafe {
			fs.TargetPWM = e.calibrate.CurrentPWM
			statuses = append(statuses, fs)
			continue
		}

		if e.identify != nil && !failSafe {
			delete(e.fanState, fan.ID)
			if fan.Driver == e.identify.Driver && fan.DevicePath == e.identify.DevicePath && fan.PWMChannel == e.identify.PWMChannel {
				targetPWM := e.identify.TestPWM
				fs.TargetPWM = targetPWM
				if err := e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, targetPWM); err != nil {
					fs.LastError = err.Error()
				}
				statuses = append(statuses, fs)
				continue
			}
			// The others go quiet so only one is heard, unless the machine
			// is warm: then they keep following their curves.
			if maxTemp < e.cfg.CriticalTempC-identifyMarginC {
				target, raw := 0, 0
				if calib.NeverStops(fan.Kind) {
					target = max(fan.MinPWM, calib.PumpDefaultMin)
					raw = hardwarePWM(fan, target)
				}
				fs.TargetPWM = target
				if err := e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, raw); err != nil {
					fs.LastError = err.Error()
				}
				statuses = append(statuses, fs)
				continue
			}
		}

		targetPWM := fan.MinPWM
		curve, hasCurve := curvesByID[fan.CurveID]
		tempC, hasTemp := 0.0, false
		if hasCurve {
			tempC, hasTemp = resolveCurveTemp(curve, hostTemps, activeVMs)
		}
		if hasTemp {
			tc := tempC
			fs.SourceTempC = &tc
		}
		test, testing := e.loadPower(fan.ID)
		label := "Load test"
		if x := e.cleaning; x != nil && x.Active {
			if p, ok := x.powers[fan.ID]; ok {
				test, testing, label = p, true, "Dust blow-out"
			}
		}
		if x := e.autotune; x != nil && x.Active {
			if p, ok := x.powers[fan.ID]; ok {
				test, testing, label = p, true, "AutoTune"
			}
		}
		if x := e.influence; x != nil && x.Active {
			if p, ok := x.powers[fan.ID]; ok {
				test, testing, label = p, true, "Impact analysis"
			}
		}
		if !testing && fan.Mode != "manual" && fan.Kind != calib.KindPump {
			test, testing, label = e.learnPowerLocked(now, maxTemp)
		}
		switch {
		case failSafe:
			targetPWM = 100
			mt := maxTemp
			fs.SourceTempC = &mt
			fs.SourceLabel = "FAIL-SAFE"
		case testing:
			targetPWM = clampPWM(test, fan.MinPWM, fan.MaxPWM)
			fs.SourceLabel = label
		case fan.Mode == "manual":
			targetPWM = clampPWM(fan.ManualPWM, fan.MinPWM, fan.MaxPWM)
			fs.SourceLabel = "Manual"
		case hasTemp:
			fs.SourceLabel = curve.Name
			st := e.stateFor(fan.ID)
			targetPWM = clampPWM(st.follow(curve, tempC, e.cfg.CriticalTempC, dt), fan.MinPWM, fan.MaxPWM)
		default:
			// No curve or no live sensor: never guess a low speed.
			delete(e.fanState, fan.ID)
			if e.hw.HandsOffIsAutomatic(fan.Driver, fan.DevicePath, fan.PWMChannel) {
				fs.SourceLabel = "No live sensor: BIOS"
				if err := e.hw.RestoreBIOS(fan.Driver, fan.DevicePath, fan.PWMChannel); err != nil {
					fs.LastError = err.Error()
				}
				statuses = append(statuses, fs)
				continue
			}
			targetPWM = 100
			fs.SourceLabel = "No live sensor: full speed"
		}

		fs.TargetPWM = targetPWM
		hwPWM := targetPWM
		if !failSafe {
			raw := hardwarePWM(fan, targetPWM)
			if steer && chassisFan(fan) && fan.Mode != "manual" && goal.minimum > raw && (fan.MaxPWM <= 0 || goal.minimum <= fan.MaxPWM) {
				raw, fs.TargetPWM = goal.minimum, max(fs.TargetPWM, goal.minimum)
			}
			if fan.Airflow == airflowIntake && len(fan.RPMTable) > 0 && fan.Mode != "manual" && air > raw {
				if fan.MaxPWM <= 0 || air <= fan.MaxPWM {
					raw = air
					fs.TargetPWM = max(fs.TargetPWM, air)
					fs.SourceLabel += " · case pressure"
				}
			}
			hwPWM = e.spinGuard(fan, raw, &fs, now)
		}
		if err := e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, hwPWM); err != nil {
			fs.LastError = err.Error()
		}
		statuses = append(statuses, fs)
	}

	if e.identify != nil && !failSafe && !e.isConfiguredFanLocked(e.identify.Driver, e.identify.DevicePath, e.identify.PWMChannel) {
		_ = e.hw.SetPWMPercent(e.identify.Driver, e.identify.DevicePath, e.identify.PWMChannel, e.identify.TestPWM)
	}

	// Compute GPU fan directives (auto/Zero-RPM, fixed, or curve).
	newGPUTargets := map[string]GPUFanDirective{}
	for _, gc := range e.cfg.GPUControls {
		// In BIOS mode guest GPUs stay with their driver.
		if e.cfg.Mode == config.ModeBIOS {
			break
		}
		if failSafe {
			newGPUTargets[gc.ID] = GPUFanDirective{Mode: "manual", PWM: 100}
			continue
		}
		switch gc.Mode {
		case "fixed":
			newGPUTargets[gc.ID] = GPUFanDirective{Mode: "manual", PWM: clampPWM(gc.FixedPWM, 0, 100)}
		case "curve":
			if curve, ok := curvesByID[gc.CurveID]; ok {
				if tempC, hasTemp := resolveCurveTemp(curve, hostTemps, activeVMs); hasTemp {
					st := e.fanState["gpu:"+gc.ID]
					if st == nil {
						st = &fanRuntimeState{}
						e.fanState["gpu:"+gc.ID] = st
					}
					pwm := st.follow(curve, tempC, e.cfg.CriticalTempC, dt)
					newGPUTargets[gc.ID] = GPUFanDirective{Mode: "manual", PWM: clampPWM(pwm, gc.MinPWM, gc.MaxPWM)}
				}
			}
		default:
			newGPUTargets[gc.ID] = GPUFanDirective{Mode: "auto", PWM: 0}
		}
	}
	e.gpuTargets = newGPUTargets

	var idCopy *IdentifyState
	if e.identify != nil {
		c := *e.identify
		idCopy = &c
	}

	var calCopy *CalibrateState
	if e.calibrate != nil {
		c := *e.calibrate
		calCopy = &c
	}

	speeds := map[string]int{}
	for _, f := range statuses {
		speeds[f.ID] = f.RPM
	}
	balance := airflowOf(e.cfg.Fans, speeds)
	if balance != nil {
		balance.Short = short
	}
	e.lastStatus = StatusSnapshot{
		Mode:      e.cfg.Mode,
		Preset:    e.cfg.Preset,
		FailSafe:  failSafe,
		Identify:  idCopy,
		Calibrate: calCopy,
		Airflow:   balance,
		Temps:     e.lastSnap.Temps,
		Fans:      statuses,
		VMs:       activeVMs,
		UpdatedAt: now,
	}
	e.observe(now, statuses, failSafe, maxTemp, activeVMs)
}

// SeedDefaultCurve points the factory curve at the CPU sensor while it has no
// source, so a freshly added fan is regulated instead of staying on BIOS.
func (e *Engine) SeedDefaultCurve() {
	snap, err := e.hw.Discover()
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.cfg.Curves {
		c := &e.cfg.Curves[i]
		if c.ID != "default-quiet" || len(c.Sources) > 0 {
			continue
		}
		for _, t := range snap.Temps {
			if t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower" {
				c.Sources = []config.SensorRef{{Source: "host", SensorID: t.ID}}
				_ = config.Save(e.cfgPath, e.cfg)
				return
			}
		}
	}
}

// Shutdown stops all writers and gives every channel back.
func (e *Engine) Shutdown() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.cancelCalibrateLocked(errors.New("server stopping"))
	e.cancelLoadTestLocked(errors.New("server stopping"))
	e.cancelInfluenceLocked(errors.New("server stopping"))
	e.cancelAutoTuneLocked(errors.New("server stopping"))
	e.cancelCleaningLocked(errors.New("server stopping"))
	_ = e.hw.RestoreAll()
}

func (e *Engine) stateFor(id string) *fanRuntimeState {
	st := e.fanState[id]
	if st == nil {
		st = &fanRuntimeState{}
		e.fanState[id] = st
	}
	return st
}

// hardwarePWM converts a logical 0..100 target into the duty to write. The
// calibrated stop floor is a raw duty, so it applies after range scaling.
func hardwarePWM(fan config.FanConfig, logical int) int {
	if calib.NeverStops(fan.Kind) {
		floor := calib.PumpFloor
		if fan.StopPWM > 0 { // it was seen stalling below this one
			floor = max(floor, fan.StopPWM+stopMargin)
		}
		return min(100, max(logical, fan.MinPWM, floor))
	}
	raw := logical
	if fan.EffMinPWM > 0 || (fan.EffMaxPWM > 0 && fan.EffMaxPWM < 100) {
		raw = scaleEffectivePWM(logical, fan.EffMinPWM, fan.EffMaxPWM)
	}
	// Where a fan stops is unknown until it is measured, and a stopped one
	// that was never seen turning raises no alarm: stay safely above that.
	if logical > 0 && len(fan.RPMTable) == 0 && fan.StartPWM == 0 && fan.StopPWM == 0 && raw < unmeasuredFloor {
		raw = unmeasuredFloor
	}
	if logical > 0 && fan.StopPWM > 0 && raw < fan.StopPWM+stopMargin {
		raw = min(100, fan.StopPWM+stopMargin)
	}
	return raw
}

// spinGuard kick-starts a stopped fan and keeps retrying while the tachometer
// reads zero, ending at full speed with an error if it never turns.
func (e *Engine) spinGuard(fan config.FanConfig, raw int, fs *FanStatus, now time.Time) int {
	st := e.stateFor(fan.ID)
	if raw <= 0 {
		st.kickstartUntil, st.kickTried, st.stalls = time.Time{}, false, 0
		return raw
	}
	// It stood still at a duty it had just been turning at: the measured stop
	// point was too optimistic, so keep it a little higher from now on.
	if fs.RPM == 0 && st.turningAt > 0 && raw < maxStallFloor {
		if e.floors == nil {
			e.floors = map[string]int{}
		}
		e.floors[fan.ID] = min(maxStallFloor, max(e.floors[fan.ID], fan.LearnedFloor, st.turningAt)+stallStep)
		if e.cfg != nil {
			for i := range e.cfg.Fans {
				if e.cfg.Fans[i].ID == fan.ID { // kept across restarts
					e.cfg.Fans[i].LearnedFloor = e.floors[fan.ID]
					_ = config.Save(e.cfgPath, e.cfg)
				}
			}
		}
		st.turningAt = 0
	}
	raw = max(raw, fan.LearnedFloor, e.floors[fan.ID])
	if fs.RPM > 0 && !now.Before(st.kickstartUntil) {
		st.turningAt = raw
	} else {
		st.turningAt = 0
	}
	hasTach := st.seenRPM || fan.MaxRPM > 0
	if calib.NeverStops(fan.Kind) && hasTach && fs.RPM == 0 {
		fs.LastError = "pump or CPU fan reports 0 RPM: running it at full speed"
		return 100
	}
	if fs.RPM > 0 {
		st.seenRPM, st.stalls, st.kickTried = true, 0, false
		if !now.Before(st.kickstartUntil) {
			st.kickstartUntil = time.Time{}
		}
	}
	start := fan.StartPWM
	if start > 0 {
		start = min(100, start+stopMargin)
	}
	kick := start
	if st.stalls > 1 {
		kick = 100
	}
	if now.Before(st.kickstartUntil) {
		return max(raw, kick)
	}
	if fs.RPM > 0 {
		return raw
	}
	if !hasTach {
		// Without a tachometer to confirm it, a single kick is all we can do.
		if !st.kickTried && start > raw {
			st.kickTried = true
			st.kickstartUntil = now.Add(kickDuration)
			return start
		}
		return raw
	}
	if st.stalls >= maxKickAttempts {
		fs.LastError = "fan stalled: 0 RPM after repeated kick-starts"
		return 100
	}
	st.stalls++
	st.kickstartUntil = now.Add(kickDuration)
	if st.stalls > 1 {
		return 100
	}
	return max(raw, start)
}

func resolveCurveTemp(curve config.CurveConfig, hostTemps map[string]float64, vms map[string]VMTelemetry) (float64, bool) {
	var vals []float64
	for _, src := range curve.Sources {
		switch {
		case src.Source == "host":
			if v, ok := hostTemps[src.SensorID]; ok {
				vals = append(vals, v)
			}
		case src.Source == config.SourceGuestGPUs:
			for _, vm := range vms {
				for _, g := range vm.GPUs {
					if g.TempEdgeC > 0 {
						vals = append(vals, g.TempEdgeC)
					}
				}
			}
		case strings.HasPrefix(src.Source, "vm:"):
			if vm, ok := vms[src.Source[3:]]; ok {
				for _, s := range vm.Sensors {
					if s.ID == src.SensorID {
						vals = append(vals, s.TempC)
					}
				}
			}
		}
	}
	if len(vals) == 0 {
		return 0, false
	}
	if curve.CombineMode == "avg" {
		sum := 0.0
		for _, v := range vals {
			sum += v
		}
		return sum / float64(len(vals)), true
	}
	m := vals[0]
	for _, v := range vals[1:] {
		if v > m {
			m = v
		}
	}
	return m, true
}

func evalCurveWithSmoothing(curve config.CurveConfig, tempC float64, st *fanRuntimeState, dt float64) int {
	rawTarget := float64(interpolateCurve(curve.Points, tempC))

	if !st.hasState || st.lastCurveID != curve.ID {
		st.hasState = true
		st.lastCurveID = curve.ID
		st.lastTempC = tempC
		st.lastTargetPWM = rawTarget
		st.currentPWM = int(math.Round(rawTarget))
		return st.currentPWM
	}

	// Hysteresis: only lower target if temp dropped by at least HysteresisC.
	if rawTarget < st.lastTargetPWM && (st.lastTempC-tempC) < curve.HysteresisC {
		rawTarget = st.lastTargetPWM
	} else {
		st.lastTempC = tempC
		st.lastTargetPWM = rawTarget
	}

	// Ramp-up / ramp-down rate limiting.
	cur := float64(st.currentPWM)
	diff := rawTarget - cur
	if diff > 0 && curve.RampUpPctPerS > 0 {
		maxStep := curve.RampUpPctPerS * dt
		if diff > maxStep {
			cur += maxStep
		} else {
			cur = rawTarget
		}
	} else if diff < 0 && curve.RampDnPctPerS > 0 {
		maxStep := curve.RampDnPctPerS * dt
		if -diff > maxStep {
			cur -= maxStep
		} else {
			cur = rawTarget
		}
	} else {
		cur = rawTarget
	}

	st.currentPWM = int(math.Round(cur))
	return st.currentPWM
}

func interpolateCurve(points []config.CurvePoint, tempC float64) int {
	if len(points) == 0 {
		return 50
	}
	sorted := make([]config.CurvePoint, len(points))
	copy(sorted, points)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].TempC < sorted[j].TempC })

	if tempC <= sorted[0].TempC {
		return sorted[0].PWM
	}
	if tempC >= sorted[len(sorted)-1].TempC {
		return sorted[len(sorted)-1].PWM
	}
	for i := 1; i < len(sorted); i++ {
		if tempC <= sorted[i].TempC {
			p0, p1 := sorted[i-1], sorted[i]
			if p1.TempC == p0.TempC {
				return p1.PWM
			}
			ratio := (tempC - p0.TempC) / (p1.TempC - p0.TempC)
			return int(math.Round(float64(p0.PWM) + ratio*float64(p1.PWM-p0.PWM)))
		}
	}
	return sorted[len(sorted)-1].PWM
}

func clampPWM(v, minV, maxV int) int {
	if maxV <= 0 {
		maxV = 100
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// emergencyTemp is what a reading counts for against the critical temperature.
// GPU hotspot, junction and memory sensors run far hotter than the card's edge
// by design (the same margin the guest agent applies).
func emergencyTemp(id, label string, tempC float64) float64 {
	name := strings.ToLower(id + " " + label)
	for _, hot := range []string{"hotspot", "hot spot", "junction", "gpu memory", " mem"} {
		if strings.Contains(name, hot) {
			return tempC - hotSensorMarginC
		}
	}
	return tempC
}

// cleanTelemetry bounds and sanitizes what a guest sent: it is untrusted input
// that ends up in the Web UI and in fan decisions.
func cleanTelemetry(sensors []VMSensor, gpus []telemetry.GPUInfo) ([]VMSensor, []telemetry.GPUInfo) {
	out := make([]VMSensor, 0, min(len(sensors), maxVMSensors))
	for _, s := range sensors {
		if len(out) == maxVMSensors {
			break
		}
		if !(s.TempC >= -40 && s.TempC <= 150) {
			continue
		}
		s.ID, s.Label = config.CleanName(s.ID), config.CleanName(s.Label)
		out = append(out, s)
	}
	if len(gpus) > maxVMGPUs {
		gpus = gpus[:maxVMGPUs]
	}
	cp := append([]telemetry.GPUInfo(nil), gpus...)
	for i := range cp {
		cp[i].ID, cp[i].Name, cp[i].Vendor = config.CleanName(cp[i].ID), config.CleanName(cp[i].Name), config.CleanName(cp[i].Vendor)
		cp[i].Note = config.CleanName(cp[i].Note)
	}
	return out, cp
}

// keepMeasurements protects calibrations from a save made by a page that was
// loaded before they finished. Changing the kind of a fan discards them.
func keepMeasurements(next, old []config.FanConfig) {
	for i := range next {
		f := &next[i]
		for _, o := range old {
			if o.ID != f.ID || o.Kind != f.Kind || len(f.RPMTable) > 0 || len(o.RPMTable) == 0 {
				continue
			}
			f.RPMTable, f.Calibration = o.RPMTable, o.Calibration
			f.StartPWM, f.StopPWM, f.MinRPM, f.MaxRPM = o.StartPWM, o.StopPWM, o.MinRPM, o.MaxRPM
			f.EffMinPWM, f.EffMaxPWM, f.LearnedFloor = o.EffMinPWM, o.EffMaxPWM, o.LearnedFloor
		}
	}
}

// measuringLocked reports that a calibration, the setup or a load test owns the fans.
func (e *Engine) measuringLocked() bool {
	return (e.calibrate != nil && e.calibrate.Active) || (e.autoSetup != nil && e.autoSetup.Active) ||
		(e.loadTest != nil && e.loadTest.Active) || (e.influence != nil && e.influence.Active) ||
		(e.autotune != nil && e.autotune.Active) ||
		(e.cleaning != nil && e.cleaning.Active)
}

// saneRPM replaces a tachometer glitch (far above anything measured for this
// fan) with the previous reading. Callers hold e.mu.
func (e *Engine) saneRPM(fan config.FanConfig, rpm int) int {
	if fan.MaxRPM <= 0 || rpm <= fan.MaxRPM*3/2+500 {
		return rpm
	}
	for _, f := range e.lastStatus.Fans {
		if f.ID == fan.ID {
			return f.RPM
		}
	}
	return fan.MaxRPM
}

// learnPowerLocked is the fan power a learning session wants tried. A warm
// machine gets full speed until it cools down again.
func (e *Engine) learnPowerLocked(now time.Time, maxTemp float64) (int, bool, string) {
	if e.sessions == nil {
		return 0, false, ""
	}
	power, on := e.sessions.Learning(now)
	if !on {
		e.relief = false
		return 0, false, ""
	}
	limit := e.cfg.CriticalTempC - learnMarginC
	switch {
	case maxTemp >= limit:
		e.relief = true
	case maxTemp < limit-learnCoolC:
		e.relief = false
	}
	if e.relief {
		return 100, true, "Learning: cooling down"
	}
	return power, true, "Learning"
}
