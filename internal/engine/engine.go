// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/hwmon"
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
	VMName         string              `json:"vm_name"`
	OS             string              `json:"os"`
	Arch           string              `json:"arch,omitempty"`
	Version        string              `json:"version,omitempty"`
	DesiredProfile string              `json:"desired_profile,omitempty"`
	Sensors        []VMSensor          `json:"sensors"`
	GPUs           []telemetry.GPUInfo `json:"gpus,omitempty"`
	UpdatedAt      time.Time           `json:"updated_at"`
	ExpiresAt      time.Time           `json:"expires_at"`
}

type fanRuntimeState struct {
	lastCurveID    string
	lastTargetPWM  float64
	lastTempC      float64
	currentPWM     int
	kickstartUntil time.Time
	hasState       bool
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
	Mode          config.Mode            `json:"mode"`
	ActiveProfile string                 `json:"active_profile"`
	FailSafe      bool                   `json:"fail_safe"`
	Identify      *IdentifyState         `json:"identify,omitempty"`
	Calibrate     *CalibrateState        `json:"calibrate,omitempty"`
	Temps         []hwmon.TempSensor     `json:"temps"`
	Fans          []FanStatus            `json:"fans"`
	VMs           map[string]VMTelemetry `json:"vms"`
	UpdatedAt     time.Time              `json:"updated_at"`
}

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
	lastSnap   *hwmon.Snapshot
	lastStatus StatusSnapshot
	lastStep   time.Time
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
func (e *Engine) IngestTelemetry(vmName, osName, arch, version, desiredProfile string, ttl time.Duration, sensors []VMSensor, gpus []telemetry.GPUInfo, now time.Time) {
	if ttl <= 0 {
		ttl = 10 * time.Second
	}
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
		e.cfg.VMs = append(e.cfg.VMs, config.VMConfig{Name: vmName, OS: osName, Enabled: true})
		_ = config.Save(e.cfgPath, e.cfg)
	}

	e.vms[vmName] = VMTelemetry{
		VMName:         vmName,
		OS:             osName,
		Arch:           arch,
		Version:        version,
		DesiredProfile: desiredProfile,
		Sensors:        sensors,
		GPUs:           gpus,
		UpdatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}
}

// SetMode changes the active operating mode and persists it.
func (e *Engine) SetMode(mode config.Mode) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Mode = mode
	if mode == config.ModeBIOS {
		for _, f := range e.cfg.Fans {
			_ = e.hw.RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel)
		}
	}
	return config.Save(e.cfgPath, e.cfg)
}

// ActivateProfile switches mode and fan/GPU settings to a named profile.
func (e *Engine) ActivateProfile(profileID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.cfg.Profiles {
		if p.ID == profileID {
			e.cfg.ActiveProfile = p.ID
			if p.Mode != "" && p.Mode != config.ModeBIOS {
				e.cfg.Mode = p.Mode
			}
			for i := range e.cfg.Fans {
				fid := e.cfg.Fans[i].ID
				if fs, ok := p.FanSettings[fid]; ok {
					if fs.Mode != "" {
						e.cfg.Fans[i].Mode = fs.Mode
					}
					if fs.CurveID != "" {
						e.cfg.Fans[i].CurveID = fs.CurveID
					}
					if fs.ManualPWM > 0 {
						e.cfg.Fans[i].ManualPWM = fs.ManualPWM
					}
				} else if cid, ok := p.FanCurves[fid]; ok {
					e.cfg.Fans[i].CurveID = cid
				}
			}
			if len(p.GPUControls) > 0 {
				e.cfg.GPUControls = append([]config.GPUControlConfig(nil), p.GPUControls...)
			}
			e.fanState = map[string]*fanRuntimeState{} // apply new profile curves immediately
			return config.Save(e.cfgPath, e.cfg)
		}
	}
	return fmt.Errorf("profile %q not found", profileID)
}

// SaveProfile snapshots the current mode, fan settings, and GPU controls into a named profile.
func (e *Engine) SaveProfile(id, name string) (config.ProfileConfig, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.Mode == config.ModeBIOS {
		return config.ProfileConfig{}, fmt.Errorf("profiles cannot be saved in BIOS mode")
	}
	fanSettings := map[string]config.ProfileFanSetting{}
	fanCurves := map[string]string{}
	for _, f := range e.cfg.Fans {
		m := f.Mode
		if m == "" {
			m = "curve"
		}
		fanSettings[f.ID] = config.ProfileFanSetting{
			Mode:      m,
			CurveID:   f.CurveID,
			ManualPWM: f.ManualPWM,
		}
		fanCurves[f.ID] = f.CurveID
	}
	prof := config.ProfileConfig{
		ID:          id,
		Name:        name,
		Mode:        e.cfg.Mode,
		FanCurves:   fanCurves,
		FanSettings: fanSettings,
		GPUControls: append([]config.GPUControlConfig(nil), e.cfg.GPUControls...),
	}
	replaced := false
	for i := range e.cfg.Profiles {
		if e.cfg.Profiles[i].ID == id {
			e.cfg.Profiles[i] = prof
			replaced = true
			break
		}
	}
	if !replaced {
		e.cfg.Profiles = append(e.cfg.Profiles, prof)
	}
	e.cfg.ActiveProfile = prof.ID
	return prof, config.Save(e.cfgPath, e.cfg)
}

// DeleteProfile removes a profile by ID.
func (e *Engine) DeleteProfile(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]config.ProfileConfig, 0, len(e.cfg.Profiles))
	for _, p := range e.cfg.Profiles {
		if p.ID != id {
			out = append(out, p)
		}
	}
	e.cfg.Profiles = out
	if e.cfg.ActiveProfile == id {
		e.cfg.ActiveProfile = ""
	}
	return config.Save(e.cfgPath, e.cfg)
}

// UpdateConfig replaces the running config and persists it.
func (e *Engine) UpdateConfig(next *config.Config) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if next.Server.AuthToken == "" {
		next.Server.AuthToken = e.cfg.Server.AuthToken
	}
	if next.Server.AuthUser == "" {
		next.Server.AuthUser = e.cfg.Server.AuthUser
	}
	if next.Server.AuthPasswordHash == "" {
		next.Server.AuthPasswordHash = e.cfg.Server.AuthPasswordHash
	}
	if len(next.Server.Users) == 0 {
		next.Server.Users = e.cfg.Server.Users
	}
	next.Server.GuestEnabled = e.cfg.Server.GuestEnabled
	next.Server.NoAuth = e.cfg.Server.NoAuth
	e.cfg = next
	e.fanState = map[string]*fanRuntimeState{} // reset hysteresis/ramp so edited curves take effect immediately
	return config.Save(e.cfgPath, e.cfg)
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
	e.mu.Lock()
	defer e.mu.Unlock()
	if !vm.Enabled {
		delete(e.vms, vm.Name)
	}
	for i := range e.cfg.VMs {
		if e.cfg.VMs[i].Name == vm.Name {
			e.cfg.VMs[i] = vm
			return config.Save(e.cfgPath, e.cfg)
		}
	}
	e.cfg.VMs = append(e.cfg.VMs, vm)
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

// SetGPUControl updates or creates a GPUControlConfig and persists it.
func (e *Engine) SetGPUControl(ctrl config.GPUControlConfig) error {
	e.mu.Lock()
	defer e.mu.Unlock()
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
	return config.Save(e.cfgPath, e.cfg)
}

func (e *Engine) Config() config.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return *e.cfg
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

// StartCalibrate runs an asynchronous Start/Stop PWM calibration for a fan.
func (e *Engine) StartCalibrate(fanID string) error {
	e.mu.Lock()
	var target *config.FanConfig
	for i := range e.cfg.Fans {
		if e.cfg.Fans[i].ID == fanID {
			f := e.cfg.Fans[i]
			target = &f
			break
		}
	}
	if target == nil {
		e.mu.Unlock()
		return fmt.Errorf("fan %q not found", fanID)
	}
	if e.calibrate != nil && e.calibrate.Active {
		e.mu.Unlock()
		return fmt.Errorf("calibration already running")
	}
	e.calibrate = &CalibrateState{Active: true, FanID: fanID, Phase: "spin-up", CurrentPWM: 50}
	e.mu.Unlock()

	go func(fan config.FanConfig) {
		readRPMOnce := func() int {
			snap, err := e.hw.Discover()
			if err != nil {
				return 0
			}
			for _, f := range snap.Fans {
				if f.Driver == fan.Driver && f.DevicePath == fan.DevicePath && f.PWMChannel == fan.PWMChannel {
					return f.RPM
				}
			}
			return 0
		}
		// Multi-sample median eliminates single-reading tach glitches (e.g. nct6798 stall spikes).
		readStableRPM := func() int {
			a := readRPMOnce()
			time.Sleep(450 * time.Millisecond)
			b := readRPMOnce()
			time.Sleep(450 * time.Millisecond)
			c := readRPMOnce()
			return median3(a, b, c)
		}
		setCal := func(phase string, pwm int, wait time.Duration) int {
			_ = e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, pwm)
			e.mu.Lock()
			if e.calibrate != nil {
				e.calibrate.Phase = phase
				e.calibrate.CurrentPWM = pwm
			}
			e.mu.Unlock()
			time.Sleep(wait)
			rpm := readStableRPM()
			e.mu.Lock()
			if e.calibrate != nil {
				e.calibrate.CurrentRPM = rpm
			}
			e.mu.Unlock()
			return rpm
		}
		waitStopped := func(phase string) {
			zeros := 0
			for w := 0; w < 8; w++ {
				if setCal(phase, 0, 2*time.Second) == 0 {
					zeros++
					if zeros >= 2 {
						return
					}
				} else {
					zeros = 0
				}
			}
		}

		// 1. Spin up to 60% to stabilize fan
		setCal("spin-up", 60, 4*time.Second)

		// 2. Coarse sweep down (50% -> 0% in 5% steps, 4.5s settle)
		coarseStall := 0
		for p := 50; p >= 0; p -= 5 {
			if setCal("finding-stop-coarse", p, 4500*time.Millisecond) == 0 {
				coarseStall = p
				break
			}
		}

		// 3. Fine 1% sweep down around coarseStall
		stopPWM := coarseStall + 5
		if stopPWM > 100 {
			stopPWM = 100
		}
		setCal("re-spin", 60, 4*time.Second)
		hi := coarseStall + 7
		if hi > 60 {
			hi = 60
		}
		lo := coarseStall - 2
		if lo < 0 {
			lo = 0
		}
		for p := hi; p >= lo; p-- {
			if setCal("finding-stop-fine", p, 5*time.Second) == 0 {
				stopPWM = p + 1
				break
			}
		}

		// 4. Verify stopPWM with sustained hold (bump +1% if it stalls, up to +5%)
		minRPM := 0
		for attempt := 0; attempt <= 5 && stopPWM <= 100; attempt++ {
			r1 := setCal("verify-stop", stopPWM, 4*time.Second)
			r2 := setCal("verify-stop", stopPWM, 4*time.Second)
			if r1 > 0 && r2 > 0 {
				minRPM = r2
				break
			}
			stopPWM++
		}

		// 5. Full stop -> coarse sweep up (5% steps) to find coarseStart
		waitStopped("stopping")
		neverStops := readStableRPM() > 0 // e.g. nouveau GPUs with a hardware min RPM floor
		effMinPWM := 0
		coarseStart := 100
		startRPM := 0
		startPWM := stopPWM
		if neverStops {
			// Fan never reaches 0 RPM; use verified minimum floor PWM as EffMinPWM.
			effMinPWM = stopPWM
			startPWM = stopPWM
			startRPM = minRPM
		} else {
			for p := 10; p <= 100; p += 5 {
				if setCal("finding-start-coarse", p, 4500*time.Millisecond) > 0 {
					coarseStart = p
					break
				}
			}

			// 6. Full stop -> fine 1% sweep up around coarseStart
			waitStopped("stopping-fine")
			sLo := coarseStart - 6
			if sLo < 1 {
				sLo = 1
			}
			sHi := coarseStart + 1
			if sHi > 100 {
				sHi = 100
			}
			startPWM = coarseStart
			for p := sLo; p <= sHi; p++ {
				if setCal("finding-start-fine", p, 5*time.Second) > 0 {
					startPWM = p
					break
				}
			}

			// 7. Verify cold-start reliability at startPWM (bump +1% if it fails, up to +5%)
			for attempt := 0; attempt <= 5 && startPWM <= 100; attempt++ {
				waitStopped("verify-start-stop")
				r1 := setCal("verify-start", startPWM, 5*time.Second)
				r2 := setCal("verify-start", startPWM, 2*time.Second)
				if r1 > 0 && r2 > 0 {
					startRPM = r2
					break
				}
				startPWM++
			}
		}

		// Ensure StartPWM >= StopPWM (physical sanity guard)
		if startPWM < stopPWM {
			startPWM = stopPWM
		}

		// 8. Coarse sweep 20% -> 100% in 10% steps to find true MaxRPM and coarse EffMaxPWM plateau
		samples := make([]pwmSample, 0, 9)
		for p := 20; p <= 100; p += 10 {
			samples = append(samples, pwmSample{pwm: p, rpm: setCal("measuring-max-coarse", p, 3500*time.Millisecond)})
		}
		coarseEffMax, maxRPM := detectEffMax(samples)

		// 9. Fine 1% sweep around coarseEffMax to pinpoint exact EffMaxPWM plateau
		fineLo := coarseEffMax - 12
		if fineLo < stopPWM {
			fineLo = stopPWM
		}
		if fineLo < 5 {
			fineLo = 5
		}
		fineHi := coarseEffMax + 4
		if fineHi > 100 {
			fineHi = 100
		}
		fineSamples := make([]pwmSample, 0, fineHi-fineLo+1)
		for p := fineLo; p <= fineHi; p++ {
			fineSamples = append(fineSamples, pwmSample{pwm: p, rpm: setCal("measuring-max-fine", p, 3500*time.Millisecond)})
		}
		effMaxPWM, fineMaxRPM := detectEffMax(fineSamples)
		if fineMaxRPM > maxRPM {
			maxRPM = fineMaxRPM
		}

		// 10. On fans that never stop (e.g. nouveau GPUs), do a fine 1% sweep upward from 0%
		// to find the exact EffMinPWM where RPM actually starts climbing above the hardware floor.
		if neverStops {
			floorRPM := setCal("measuring-min-fine", 0, 4*time.Second)
			if floorRPM > 0 {
				minRPM = floorRPM
			}
			effMinPWM = 0
			for p := 1; p <= effMaxPWM && p <= 50; p++ {
				rpm := setCal("measuring-min-fine", p, 3500*time.Millisecond)
				if rpm > floorRPM+60 {
					effMinPWM = p - 1
					if effMinPWM < 0 {
						effMinPWM = 0
					}
					break
				}
			}
			stopPWM = effMinPWM
			startPWM = effMinPWM
			startRPM = minRPM
		}

		e.mu.Lock()
		for i := range e.cfg.Fans {
			if e.cfg.Fans[i].ID == fan.ID {
				e.cfg.Fans[i].StopPWM = stopPWM
				e.cfg.Fans[i].StartPWM = startPWM
				e.cfg.Fans[i].EffMinPWM = effMinPWM
				e.cfg.Fans[i].EffMaxPWM = effMaxPWM
				e.cfg.Fans[i].MinRPM = minRPM
				e.cfg.Fans[i].MaxRPM = maxRPM
				break
			}
		}
		_ = config.Save(e.cfgPath, e.cfg)
		if e.calibrate != nil {
			e.calibrate.StopPWM = stopPWM
			e.calibrate.StartPWM = startPWM
			e.calibrate.MinRPM = minRPM
			e.calibrate.StartRPM = startRPM
			e.calibrate.MaxRPM = maxRPM
			e.calibrate.EffMinPWM = effMinPWM
			e.calibrate.EffMaxPWM = effMaxPWM
			e.calibrate.Phase = "done"
			e.calibrate.Active = false
			e.calibrate.Done = true
		}
		e.mu.Unlock()
	}(*target)

	return nil
}

type pwmSample struct{ pwm, rpm int }

func detectEffMax(samples []pwmSample) (effMaxPWM, maxRPM int) {
	for _, s := range samples {
		if s.rpm > maxRPM {
			maxRPM = s.rpm
		}
	}
	if maxRPM <= 0 {
		return 100, 0
	}
	threshold := int(float64(maxRPM) * 0.97)
	for _, s := range samples {
		if s.rpm >= threshold {
			return s.pwm, maxRPM
		}
	}
	return 100, maxRPM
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

func median3(a, b, c int) int {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b, c = c, b
	}
	if a > b {
		a, b = b, a
	}
	return b
}

// StartIdentify pulses a single PWM channel at testPWM for duration while keeping other fans quiet.
func (e *Engine) StartIdentify(driver, devPath string, pwmChannel, testPWM int, duration time.Duration, now time.Time) {
	if duration <= 0 {
		duration = 10 * time.Second
	}
	if testPWM < 0 {
		testPWM = 0
	}
	if testPWM > 100 {
		testPWM = 100
	}
	e.mu.Lock()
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
	} else if e.lastSnap == nil {
		e.lastSnap = &hwmon.Snapshot{}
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
		if (referencedHostSensors[t.ID] || isReliable) && t.TempC > maxTemp {
			maxTemp = t.TempC
		}
	}
	if e.cfg.Mode == config.ModeVMAssisted {
		for _, vm := range activeVMs {
			for _, s := range vm.Sensors {
				if s.TempC > maxTemp {
					maxTemp = s.TempC
				}
			}
		}
	}

	failSafe := maxTemp >= e.cfg.CriticalTempC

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

	statuses := make([]FanStatus, 0, len(e.cfg.Fans))
	for _, fan := range e.cfg.Fans {
		fs := FanStatus{
			ID:      fan.ID,
			Name:    fan.Name,
			RPM:     rpmByFanID[fmt.Sprintf("%s:%s:%d", fan.Driver, fan.DevicePath, fan.PWMChannel)],
			CurveID: fan.CurveID,
		}
		if !fan.Enabled {
			statuses = append(statuses, fs)
			continue
		}

		if e.calibrate != nil && e.calibrate.Active && e.calibrate.FanID == fan.ID {
			fs.TargetPWM = e.calibrate.CurrentPWM
			statuses = append(statuses, fs)
			continue
		}

		if e.identify != nil && !failSafe {
			if fan.Driver == e.identify.Driver && fan.DevicePath == e.identify.DevicePath && fan.PWMChannel == e.identify.PWMChannel {
				targetPWM := e.identify.TestPWM
				fs.TargetPWM = targetPWM
				if err := e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, targetPWM); err != nil {
					fs.LastError = err.Error()
				}
			} else {
				targetPWM := fan.MinPWM
				fs.TargetPWM = targetPWM
				if err := e.hw.SetPWMPercent(fan.Driver, fan.DevicePath, fan.PWMChannel, targetPWM); err != nil {
					fs.LastError = err.Error()
				}
			}
			statuses = append(statuses, fs)
			continue
		}

		if e.cfg.Mode == config.ModeBIOS && !failSafe {
			fs.SourceLabel = "BIOS Auto"
			if err := e.hw.RestoreBIOS(fan.Driver, fan.DevicePath, fan.PWMChannel); err != nil {
				fs.LastError = err.Error()
			}
			statuses = append(statuses, fs)
			continue
		}

		targetPWM := fan.MinPWM
		if failSafe {
			targetPWM = 100
			mt := maxTemp
			fs.SourceTempC = &mt
			fs.SourceLabel = "FAIL-SAFE"
		} else if e.cfg.Mode == config.ModeManual || fan.Mode == "manual" {
			targetPWM = clampPWM(fan.ManualPWM, fan.MinPWM, fan.MaxPWM)
			fs.SourceLabel = "Manual"
			if curve, ok := curvesByID[fan.CurveID]; ok {
				if tempC, hasTemp := resolveCurveTemp(curve, hostTemps, activeVMs, e.cfg.Mode == config.ModeVMAssisted); hasTemp {
					tc := tempC
					fs.SourceTempC = &tc
				}
			}
		} else if curve, ok := curvesByID[fan.CurveID]; ok {
			tempC, hasTemp := resolveCurveTemp(curve, hostTemps, activeVMs, e.cfg.Mode == config.ModeVMAssisted)
			if hasTemp {
				tc := tempC
				fs.SourceTempC = &tc
				fs.SourceLabel = curve.Name
				st := e.fanState[fan.ID]
				if st == nil {
					st = &fanRuntimeState{}
					e.fanState[fan.ID] = st
				}
				targetPWM = evalCurveWithSmoothing(curve, tempC, st, dt)
				if fan.StopPWM > 0 && targetPWM > 0 && targetPWM < fan.StopPWM {
					targetPWM = fan.StopPWM
				}
				targetPWM = clampPWM(targetPWM, fan.MinPWM, fan.MaxPWM)
			}
		}

		// Kickstart from 0 RPM if StartPWM is configured.
		if !failSafe && targetPWM > 0 && fan.StartPWM > targetPWM {
			st := e.fanState[fan.ID]
			if st == nil {
				st = &fanRuntimeState{}
				e.fanState[fan.ID] = st
			}
			if fs.RPM == 0 && st.kickstartUntil.IsZero() {
				st.kickstartUntil = now.Add(2 * time.Second)
			}
			if now.Before(st.kickstartUntil) {
				targetPWM = fan.StartPWM
			} else if fs.RPM > 0 {
				st.kickstartUntil = time.Time{}
			}
		}

		fs.TargetPWM = targetPWM
		hwPWM := targetPWM
		if !failSafe && (fan.EffMinPWM > 0 || (fan.EffMaxPWM > 0 && fan.EffMaxPWM < 100)) {
			hwPWM = scaleEffectivePWM(targetPWM, fan.EffMinPWM, fan.EffMaxPWM)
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
		if failSafe {
			newGPUTargets[gc.ID] = GPUFanDirective{Mode: "manual", PWM: 100}
			continue
		}
		switch gc.Mode {
		case "fixed":
			newGPUTargets[gc.ID] = GPUFanDirective{Mode: "manual", PWM: clampPWM(gc.FixedPWM, 0, 100)}
		case "curve":
			if curve, ok := curvesByID[gc.CurveID]; ok {
				if tempC, hasTemp := resolveCurveTemp(curve, hostTemps, activeVMs, true); hasTemp {
					st := e.fanState["gpu:"+gc.ID]
					if st == nil {
						st = &fanRuntimeState{}
						e.fanState["gpu:"+gc.ID] = st
					}
					pwm := evalCurveWithSmoothing(curve, tempC, st, dt)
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

	e.lastStatus = StatusSnapshot{
		Mode:          e.cfg.Mode,
		ActiveProfile: e.cfg.ActiveProfile,
		FailSafe:      failSafe,
		Identify:      idCopy,
		Calibrate:     calCopy,
		Temps:         e.lastSnap.Temps,
		Fans:          statuses,
		VMs:           activeVMs,
		UpdatedAt:     now,
	}
}

// Shutdown restores BIOS control on all configured fans.
func (e *Engine) Shutdown() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, f := range e.cfg.Fans {
		if f.Enabled {
			_ = e.hw.RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel)
		}
	}
}

func resolveCurveTemp(curve config.CurveConfig, hostTemps map[string]float64, vms map[string]VMTelemetry, allowVM bool) (float64, bool) {
	var vals []float64
	for _, src := range curve.Sources {
		if src.Source == "host" {
			if v, ok := hostTemps[src.SensorID]; ok {
				vals = append(vals, v)
			}
		} else if allowVM && len(src.Source) > 3 && src.Source[:3] == "vm:" {
			vmName := src.Source[3:]
			if vm, ok := vms[vmName]; ok {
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
