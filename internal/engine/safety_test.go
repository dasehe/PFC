// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/calib"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/telemetry"
)

type rig struct {
	t    *testing.T
	dir  string
	base string
}

// newRig fakes a Nuvoton chip whose BIOS mode is Smart Fan IV (pwm1_enable=5).
func newRig(t *testing.T) *rig {
	t.Helper()
	base := t.TempDir()
	r := &rig{t: t, base: base, dir: filepath.Join(base, "hwmon0")}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"name": "nct6798", "temp1_input": "50000", "pwm1": "128", "pwm1_enable": "5", "fan1_input": "900"} {
		r.write(k, v)
	}
	return r
}

func (r *rig) write(name, value string) {
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(value), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(name string) string {
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func (r *rig) engine(fan config.FanConfig, pwm int, sources ...string) *Engine {
	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeAuto
	fan.ID, fan.Driver, fan.DevicePath, fan.PWMChannel, fan.Enabled, fan.CurveID = "f", "nct6798", "hwmon0", 1, true, "c"
	cfg.Fans = []config.FanConfig{fan}
	curve := config.CurveConfig{ID: "c", Points: []config.CurvePoint{{TempC: 30, PWM: pwm}}}
	for _, s := range sources {
		if s == "vm" {
			curve.Sources = append(curve.Sources, config.SensorRef{Source: "vm:x", SensorID: "gpu_edge"})
		} else {
			curve.Sources = append(curve.Sources, config.SensorRef{Source: "host", SensorID: "nct6798:hwmon0:temp1"})
		}
	}
	cfg.Curves = []config.CurveConfig{curve}
	return New(cfg, filepath.Join(r.base, "config.json"), hwmon.NewManager(r.base))
}

func TestStopFloorAppliesAfterRangeScaling(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100, StopPWM: 30, EffMaxPWM: 80}, 30, "host")
	e.Step(time.Now())
	if got := r.read("pwm1"); got != "89" { // stop 30 % + margin, not the scaled 24 %
		t.Fatalf("expected raw 89, got %s", got)
	}
}

func TestMissingSensorReturnsToBIOS(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 70, "vm")
	e.Step(time.Now())
	if r.read("pwm1_enable") != "5" || r.read("pwm1") != "128" {
		t.Fatalf("fan must stay with the BIOS, enable=%s pwm=%s", r.read("pwm1_enable"), r.read("pwm1"))
	}

	// A sensor that disappears while driving the fan hands it back.
	r2 := newRig(t)
	e = r2.engine(config.FanConfig{MaxPWM: 100}, 70, "host")
	e.Step(time.Now())
	if r2.read("pwm1_enable") != "1" {
		t.Fatal("expected manual control")
	}
	_ = os.Remove(filepath.Join(r2.dir, "temp1_input"))
	e.Step(time.Now())
	if got := r2.read("pwm1_enable"); got != "5" {
		t.Fatalf("expected original mode 5, got %s", got)
	}
}

func TestMissingSensorFullSpeedWhenBIOSModeIsManual(t *testing.T) {
	r := newRig(t)
	r.write("pwm1_enable", "1")
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "vm")
	e.Step(time.Now())
	if got := r.read("pwm1"); got != "255" {
		t.Fatalf("expected full speed, got %s", got)
	}
}

func TestShutdownRestoresOriginalModeAndStopsWriting(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	e.Step(time.Now())
	e.Shutdown()
	if got := r.read("pwm1_enable"); got != "5" {
		t.Fatalf("expected original mode 5, got %s", got)
	}
	e.Step(time.Now())
	if got := r.read("pwm1_enable"); got != "5" {
		t.Fatalf("step after shutdown took control again (%s)", got)
	}
}

func TestRemovingFanRestoresIt(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	e.Step(time.Now())
	next := e.Config()
	next.Fans = nil
	if err := e.UpdateConfig(&next); err != nil {
		t.Fatal(err)
	}
	if got := r.read("pwm1_enable"); got != "5" {
		t.Fatalf("expected original mode 5, got %s", got)
	}
}

func TestStalledFanIsRetriedThenFullSpeed(t *testing.T) {
	r := newRig(t)
	r.write("fan1_input", "0")
	e := r.engine(config.FanConfig{MaxPWM: 100, StartPWM: 60, MaxRPM: 1500}, 30, "host")
	start := time.Now()
	for s := 0; s <= 12; s++ {
		e.Step(start.Add(time.Duration(s) * time.Second))
	}
	st := e.Status().Fans[0]
	if r.read("pwm1") != "255" || st.LastError == "" {
		t.Fatalf("expected full speed with a stall error, pwm=%s err=%q", r.read("pwm1"), st.LastError)
	}
}

func TestCalibrationAbortsOnHeatAndKeepsValues(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100, StopPWM: 22, StartPWM: 33}, 40, "host")
	e.Step(time.Now())
	if err := e.StartCalibrate("f"); err != nil {
		t.Fatal(err)
	}
	e.cfg.Curves[0].Sources = []config.SensorRef{{Source: "host", SensorID: "nct6798:hwmon0:temp1"}}
	r.write("temp1_input", "90000")
	e.Step(time.Now())
	if r.read("pwm1") != "255" {
		t.Fatalf("fail-safe must override calibration, pwm=%s", r.read("pwm1"))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		e.mu.RLock()
		done, cause := e.calibrate.Done, e.calibrate.Error
		e.mu.RUnlock()
		if done {
			if cause == "" {
				t.Fatal("expected an abort reason")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("calibration did not stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if f := e.Config().Fans[0]; f.StopPWM != 22 || f.StartPWM != 33 {
		t.Fatalf("aborted run overwrote the calibration: %+v", f)
	}
	if err := e.StartCalibrate("f"); err == nil {
		t.Fatal("calibration must be refused while hot")
	}
}

func TestGuestInputIsBoundedAndSanitized(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	now := time.Now()
	e.IngestTelemetry(`<img src=x onerror='a()'>`, "linux", "", "", 24*time.Hour,
		[]VMSensor{{ID: "a", TempC: 5000}, {ID: "b", Label: `x"y`, TempC: 50}},
		[]telemetry.GPUInfo{{ID: "g'0", Name: "<b>"}}, now)
	for name, vm := range e.vms {
		if strings.ContainsAny(name+vm.Sensors[0].Label+vm.GPUs[0].ID+vm.GPUs[0].Name, `<>"'`) {
			t.Fatalf("markup survived: %q %+v", name, vm)
		}
		if len(vm.Sensors) != 1 || vm.ExpiresAt.Sub(now) > maxTelemetryTTL {
			t.Fatalf("limits not applied: %+v", vm)
		}
	}
}

func TestUnsafeConfigRejected(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	next := e.Config()
	next.CriticalTempC = 500
	if err := e.UpdateConfig(&next); err == nil {
		t.Fatal("a fail-safe at 500 C must be rejected")
	}
}

func TestBIOSModeWritesNothingEvenWhenHot(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	e.cfg.Mode = config.ModeBIOS
	r.write("temp1_input", "99000")
	e.Step(time.Now())
	if r.read("pwm1_enable") != "5" || r.read("pwm1") != "128" || e.Status().FailSafe {
		t.Fatal("BIOS mode must leave the hardware alone")
	}
	if err := e.StartCalibrate("f"); err == nil {
		t.Fatal("calibration must be refused in BIOS mode")
	}
	e.StartIdentify("nct6798", "hwmon0", 1, 100, time.Second, time.Now())
	if r.read("pwm1") != "128" {
		t.Fatal("identify wrote in BIOS mode")
	}
}

func TestPumpKeepsItsFloorAndGoesFullWhenStalled(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{Kind: "pump", MinPWM: 0, MaxPWM: 100, MaxRPM: 2800}, 0, "host")
	e.Step(time.Now())
	if got := r.read("pwm1"); got != "76" { // 30 %
		t.Fatalf("pump below its floor: %s", got)
	}
	r.write("fan1_input", "0")
	e.Step(time.Now())
	if r.read("pwm1") != "255" || e.Status().Fans[0].LastError == "" {
		t.Fatal("stalled pump must run at full speed with an error")
	}
}

func TestGuestGPUsFollowTheModeAndFeedTheSystemCurve(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	e.cfg.GPUControls = []config.GPUControlConfig{{ID: "vm:x:gpu0", Mode: "fixed", FixedPWM: 60}}
	e.cfg.Curves[0].Sources = append(e.cfg.Curves[0].Sources, config.SensorRef{Source: config.SourceGuestGPUs})
	// A machine that did not exist when the curve was made.
	now := time.Now()
	e.IngestTelemetry("x", "linux", "", "", time.Minute, nil, []telemetry.GPUInfo{{ID: "gpu0", TempEdgeC: 77}}, now)
	e.Step(now)
	if got := *e.Status().Fans[0].SourceTempC; got != 77 {
		t.Fatalf("the hottest guest GPU must drive the curve, got %v", got)
	}
	if e.GPUTargetsForVM("x")["gpu0"].PWM != 60 {
		t.Fatal("automatic mode must drive the guest GPU")
	}
	if err := e.SetMode(config.ModeBIOS); err != nil {
		t.Fatal(err)
	}
	e.Step(now)
	if len(e.GPUTargetsForVM("x")) != 0 {
		t.Fatal("BIOS mode must leave guest GPUs alone")
	}
}

func TestPoweredOffVMRaisesNoAlert(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	running := false
	e.Observe(alerts.New(func() alerts.Settings { return alerts.Settings{} }), nil)
	e.SetVMPower(func(string) (bool, bool) { return running, true })
	t0 := time.Now()
	e.IngestTelemetry("x", "linux", "", "", 5*time.Second, nil, nil, t0)
	e.Step(t0)
	for s := 10; s <= 40; s += 10 {
		e.Step(t0.Add(time.Duration(s) * time.Second))
	}
	if _, active, _ := e.Alerts().Snapshot(); len(active) != 0 {
		t.Fatalf("a machine that is off is not a problem: %v", active)
	}
	running = true
	for s := 50; s <= 80; s += 10 {
		e.Step(t0.Add(time.Duration(s) * time.Second))
	}
	if _, active, _ := e.Alerts().Snapshot(); len(active) != 1 {
		t.Fatalf("a running machine that went silent is: %v", active)
	}
}

func TestCustomBehaviourSurvivesPresetsAndHandEditsLeaveThem(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	e.cfg.Preset = "custom"
	if err := e.ApplyPreset("quiet"); err != nil {
		t.Fatal(err)
	}
	if e.cfg.Fans[0].CurveID == "c" || e.cfg.Preset != "quiet" {
		t.Fatalf("preset not applied: %+v", e.cfg.Fans[0])
	}
	if err := e.ApplyPreset("custom"); err != nil {
		t.Fatal(err)
	}
	if e.cfg.Fans[0].CurveID != "c" {
		t.Fatal("the hand made setup was not restored")
	}
	_ = e.ApplyPreset("quiet")
	next := e.Config()
	next.UIPrefs.HiddenSensors = []string{"x"}
	if err := e.UpdateConfig(&next); err != nil || e.cfg.Preset != "quiet" {
		t.Fatalf("an unrelated save left the preset: %v %s", err, e.cfg.Preset)
	}
	edit := e.Config() // the engine keeps the pointer it was given
	edit.Fans[0].Mode, edit.Fans[0].ManualPWM = "manual", 50
	if err := e.UpdateConfig(&edit); err != nil || e.cfg.Preset != "custom" {
		t.Fatalf("a hand edit must show as custom: %v %s", err, e.cfg.Preset)
	}
}

func TestResponseTimeSmoothsSpikesButNotTheFailSafe(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 30, "host")
	e.cfg.Curves[0].Points = []config.CurvePoint{{TempC: 40, PWM: 20}, {TempC: 80, PWM: 100}}
	e.cfg.Curves[0].ResponseS = 10
	t0 := time.Now()
	e.Step(t0)
	calm := e.Status().Fans[0].TargetPWM
	r.write("temp1_input", "70000")
	e.Step(t0.Add(time.Second))
	if got := e.Status().Fans[0].TargetPWM; got > calm+10 {
		t.Fatalf("a one second spike moved the fan %d -> %d", calm, got)
	}
	r.write("temp1_input", "95000")
	e.Step(t0.Add(2 * time.Second))
	if e.Status().Fans[0].TargetPWM != 100 {
		t.Fatal("the fail-safe must not wait for the average")
	}
}

func TestPresetsRewriteAutomaticCurves(t *testing.T) {
	r := newRig(t)
	r.write("temp1_input", "62000")
	e := r.engine(config.FanConfig{MaxPWM: 100}, 40, "host")
	targets := map[string]int{}
	for _, name := range []string{"quiet", "balanced", "performance"} {
		if err := e.ApplyPreset(name); err != nil {
			t.Fatal(err)
		}
		e.Step(time.Now())
		targets[name] = e.Status().Fans[0].TargetPWM
	}
	if !(targets["quiet"] < targets["balanced"] && targets["balanced"] < targets["performance"]) {
		t.Fatalf("%v", targets)
	}
	if e.ApplyPreset("turbo") == nil {
		t.Fatal("unknown preset accepted")
	}
}

func TestGPUHotspotDoesNotTripTheFailSafeAtNormalTemperatures(t *testing.T) {
	r := newRig(t)
	e := r.engine(config.FanConfig{MaxPWM: 100}, 30, "host")
	now := time.Now()
	for _, c := range []struct {
		edge, hotspot float64
		want          bool
	}{{68, 88, false}, {70, 99, false}, {70, 101, true}, {86, 90, true}} {
		e.failSafe = false
		e.IngestTelemetry("x", "windows", "", "", time.Minute, []VMSensor{{ID: "gpu_edge", TempC: c.edge}, {ID: "gpu_hotspot", TempC: c.hotspot}}, nil, now)
		e.Step(now)
		if got := e.Status().FailSafe; got != c.want {
			t.Fatalf("edge %v hotspot %v: fail-safe %v", c.edge, c.hotspot, got)
		}
	}
	for label, id := range map[string]string{"junction": "amdgpu_temp2", "mem": "amdgpu_temp3"} {
		if got := emergencyTemp(id, label, 95); got != 80 {
			t.Fatalf("%s counts as %v", label, got)
		}
	}
}

// An interrupted setup leaves fans unmeasured: the curve must not stop them.
func TestUnmeasuredFanIsNotDrivenBelowTheSafeFloor(t *testing.T) {
	fan := config.FanConfig{MaxPWM: 100}
	for logical, want := range map[int]int{0: 0, 20: 35, 26: 35, 60: 60} {
		if got := hardwarePWM(fan, logical); got != want {
			t.Fatalf("%d%%: %d, want %d", logical, got, want)
		}
	}
	fan.StartPWM, fan.StopPWM = 22, 18 // measured: the floor no longer applies
	if got := hardwarePWM(fan, 25); got != 25 {
		t.Fatalf("measured fan: %d", got)
	}
}

func TestStaleSaveKeepsTheCalibration(t *testing.T) {
	old := []config.FanConfig{{ID: "f", Kind: "fan", StopPWM: 18, Calibration: "ok", RPMTable: []calib.Point{{PWM: 100, RPM: 900}}}}
	next := []config.FanConfig{{ID: "f", Kind: "fan"}}
	keepMeasurements(next, old)
	if next[0].StopPWM != 18 || len(next[0].RPMTable) != 1 {
		t.Fatalf("lost: %+v", next[0])
	}
	next = []config.FanConfig{{ID: "f", Kind: "pump"}}
	keepMeasurements(next, old)
	if len(next[0].RPMTable) != 0 {
		t.Fatal("kept across a change of kind")
	}
}

func TestFindingAFanQuietsTheOthersOnlyWhileCool(t *testing.T) {
	r := newRig(t)
	r.write("pwm2", "128")
	r.write("pwm2_enable", "5")
	r.write("fan2_input", "900")
	eng := r.engine(config.FanConfig{MaxPWM: 100}, 60, "host")
	eng.cfg.Fans = append(eng.cfg.Fans, config.FanConfig{ID: "g", Driver: "nct6798", DevicePath: "hwmon0", PWMChannel: 2, MaxPWM: 100, Enabled: true, CurveID: "c"})
	now := time.Now()
	eng.Step(now)
	normal := r.read("pwm2")
	eng.StartIdentify("nct6798", "hwmon0", 1, 100, 15*time.Second, now)
	if r.read("pwm1") != "255" || r.read("pwm2") != "0" {
		t.Fatalf("cool: %s %s", r.read("pwm1"), r.read("pwm2"))
	}
	r.write("temp1_input", "70000")
	eng.Step(now.Add(time.Second))
	if r.read("pwm2") == "0" {
		t.Fatal("stopped a fan on a warm machine")
	}
	r.write("temp1_input", "50000")
	eng.Step(now.Add(20 * time.Second))
	if r.read("pwm1") != normal || eng.Status().Identify != nil {
		t.Fatalf("not restored: %s want %s", r.read("pwm1"), normal)
	}
}

func TestCPUFanNeverStops(t *testing.T) {
	fan := config.FanConfig{Kind: calib.KindCPU, MaxPWM: 100}
	for logical, want := range map[int]int{0: 30, 20: 30, 60: 60} {
		if got := hardwarePWM(fan, logical); got != want {
			t.Fatalf("%d%%: %d, want %d", logical, got, want)
		}
	}
}

// Seen on an nct6798: a fan measured as turning down to 20 % stalls at 22 %,
// is kicked, stalls again, for ever.
func TestAFanThatStallsIsKeptHigher(t *testing.T) {
	eng := &Engine{fanState: map[string]*fanRuntimeState{}}
	fan := config.FanConfig{ID: "f", MaxRPM: 1400, StartPWM: 23, StopPWM: 20}
	now := time.Now()
	drive := func(raw, rpm int) int {
		now = now.Add(time.Second)
		return eng.spinGuard(fan, raw, &FanStatus{RPM: rpm}, now)
	}
	drive(25, 220)
	drive(25, 220)
	drive(25, 0) // stalls
	now = now.Add(kickDuration)
	drive(25, 800)
	if got := drive(25, 300); got != 28 {
		t.Fatalf("after one stall: %d", got)
	}
	drive(25, 280)
	drive(25, 0)
	now = now.Add(kickDuration)
	drive(25, 800)
	if got := drive(25, 350); got != 31 {
		t.Fatalf("after two: %d", got)
	}
	if got := drive(60, 900); got != 60 {
		t.Fatalf("higher duties unchanged: %d", got)
	}
}

func TestTachometerGlitchIsNotShown(t *testing.T) {
	eng := &Engine{}
	eng.lastStatus.Fans = []FanStatus{{ID: "f", RPM: 450}}
	fan := config.FanConfig{ID: "f", MaxRPM: 1300}
	if got := eng.saneRPM(fan, 13775); got != 450 {
		t.Fatalf("glitch shown: %d", got)
	}
	if got := eng.saneRPM(fan, 1310); got != 1310 {
		t.Fatalf("real reading lost: %d", got)
	}
}

func TestALearnedFloorSurvivesARestart(t *testing.T) {
	r := newRig(t)
	eng := r.engine(config.FanConfig{MaxPWM: 100, MaxRPM: 1400, StartPWM: 23, StopPWM: 20}, 40, "host")
	now := time.Now()
	for _, rpm := range []int{900, 900, 0} {
		now = now.Add(time.Second)
		eng.spinGuard(eng.cfg.Fans[0], 25, &FanStatus{RPM: rpm}, now)
	}
	saved, err := config.Load(filepath.Join(r.base, "config.json"))
	if err != nil || saved.Fans[0].LearnedFloor != 28 {
		t.Fatalf("%v %+v", err, saved.Fans)
	}
}
