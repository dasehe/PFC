// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/hwmon"
)

func TestInterpolateHysteresisAndRamp(t *testing.T) {
	curve := config.CurveConfig{
		HysteresisC:   3.0,
		RampUpPctPerS: 20.0,
		RampDnPctPerS: 5.0,
		Points: []config.CurvePoint{
			{TempC: 40, PWM: 30},
			{TempC: 60, PWM: 70},
		},
	}

	if got := interpolateCurve(curve.Points, 50); got != 50 {
		t.Fatalf("expected midpoint 50, got %d", got)
	}

	st := &fanRuntimeState{}
	// Initial step at 60C -> 70%
	if got := evalCurveWithSmoothing(curve, 60, st, 1.0); got != 70 {
		t.Fatalf("expected initial 70, got %d", got)
	}
	// Temp drops only 1.5C (< 3C hysteresis) -> holds 70%
	if got := evalCurveWithSmoothing(curve, 58.5, st, 1.0); got != 70 {
		t.Fatalf("expected hysteresis hold 70, got %d", got)
	}
	// Temp drops 20C to 40C (target 30%) -> ramp down limited to 5%/s -> 65%
	if got := evalCurveWithSmoothing(curve, 40, st, 1.0); got != 65 {
		t.Fatalf("expected ramp-down 65, got %d", got)
	}
}

func TestEngineVMAssistedWithTTLFallbackAndFailSafe(t *testing.T) {
	tmp := t.TempDir()
	hw0 := filepath.Join(tmp, "hwmon0")
	if err := os.MkdirAll(hw0, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(hw0, "name"), []byte("nct6798\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "temp1_input"), []byte("40000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "fan1_input"), []byte("1000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "pwm1"), []byte("64\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "pwm1_enable"), []byte("2\n"), 0o644)

	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeVMAssisted
	cfg.CriticalTempC = 85
	cfg.Fans = []config.FanConfig{
		{
			ID:         "case1",
			Name:       "Case 1",
			Driver:     "nct6798",
			DevicePath: "hwmon0",
			PWMChannel: 1,
			FanChannel: 1,
			MinPWM:     20,
			MaxPWM:     100,
			CurveID:    "mix",
			Enabled:    true,
		},
	}
	cfg.Curves = []config.CurveConfig{
		{
			ID:          "mix",
			CombineMode: "max",
			Sources: []config.SensorRef{
				{Source: "host", SensorID: "nct6798:hwmon0:temp1"},
				{Source: "vm:gaming", SensorID: "gpu_edge"},
			},
			Points: []config.CurvePoint{
				{TempC: 40, PWM: 30},
				{TempC: 80, PWM: 90},
			},
		},
	}

	eng := New(cfg, filepath.Join(tmp, "config.json"), hwmon.NewManager(tmp))
	t0 := time.Now()

	// VM reports 80C -> fan should target 90%
	eng.IngestTelemetry("gaming", "windows", "amd64", "v0.1.0", "", 5*time.Second, []VMSensor{{ID: "gpu_edge", TempC: 80}}, nil, t0)
	eng.Step(t0)
	if st := eng.Status(); st.Fans[0].TargetPWM != 90 {
		t.Fatalf("expected 90%% from VM temp, got %d%%", st.Fans[0].TargetPWM)
	}

	// After TTL expires, falls back to host 40C -> 30%
	eng.Step(t0.Add(6 * time.Second))
	if st := eng.Status(); st.Fans[0].TargetPWM != 30 || len(st.VMs) != 0 {
		t.Fatalf("expected fallback to 30%% and 0 VMs, got %d%% (vms=%d)", st.Fans[0].TargetPWM, len(st.VMs))
	}

	// Critical temp fail-safe -> 100%
	_ = os.WriteFile(filepath.Join(hw0, "temp1_input"), []byte("88000\n"), 0o644)
	eng.Step(t0.Add(7 * time.Second))
	if st := eng.Status(); !st.FailSafe || st.Fans[0].TargetPWM != 100 {
		t.Fatalf("expected fail-safe 100%%, got failSafe=%v pwm=%d", st.FailSafe, st.Fans[0].TargetPWM)
	}
}

func TestIdentifyPulseAndExpiry(t *testing.T) {
	tmp := t.TempDir()
	hw0 := filepath.Join(tmp, "hwmon0")
	_ = os.MkdirAll(hw0, 0o755)
	_ = os.WriteFile(filepath.Join(hw0, "name"), []byte("nct6798\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "temp1_input"), []byte("40000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "fan1_input"), []byte("1200\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "pwm1"), []byte("64\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hw0, "pwm1_enable"), []byte("2\n"), 0o644)

	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeHost
	cfg.Fans = []config.FanConfig{{
		ID: "f1", Name: "Fan 1", Driver: "nct6798", DevicePath: "hwmon0",
		PWMChannel: 1, FanChannel: 1, MinPWM: 25, MaxPWM: 100, Enabled: true, CurveID: "flat",
	}}
	cfg.Curves = []config.CurveConfig{{
		ID:      "flat",
		Sources: []config.SensorRef{{Source: "host", SensorID: "nct6798:hwmon0:temp1"}},
		Points:  []config.CurvePoint{{TempC: 40, PWM: 25}},
	}}
	eng := New(cfg, filepath.Join(tmp, "config.json"), hwmon.NewManager(tmp))
	t0 := time.Now()
	eng.Step(t0)

	eng.StartIdentify("nct6798", "hwmon0", 1, 95, 5*time.Second, t0)
	if st := eng.Status(); st.Identify == nil || st.Fans[0].TargetPWM != 95 {
		t.Fatalf("expected identify 95%%, got %+v", st)
	}
	eng.Step(t0.Add(6 * time.Second))
	if st := eng.Status(); st.Identify != nil || st.Fans[0].TargetPWM != 25 {
		t.Fatalf("expected identify expired and restored to 25%%, got %+v", st)
	}
}

func TestMedian3(t *testing.T) {
	if got := median3(0, 2591, 0); got != 0 {
		t.Fatalf("expected median3(0, 2591, 0) = 0, got %d", got)
	}
	if got := median3(420, 415, 430); got != 420 {
		t.Fatalf("expected median3(420, 415, 430) = 420, got %d", got)
	}
	if got := median3(100, 100, 100); got != 100 {
		t.Fatalf("expected median3(100, 100, 100) = 100, got %d", got)
	}
}

func TestCurveSwitchResetsHysteresis(t *testing.T) {
	st := &fanRuntimeState{}
	cpuCurve := config.CurveConfig{
		ID:          "cpu-curve",
		HysteresisC: 5.0,
		Points:      []config.CurvePoint{{TempC: 35, PWM: 25}, {TempC: 80, PWM: 100}},
	}
	gpuCurve := config.CurveConfig{
		ID:          "gpu-curve",
		HysteresisC: 3.0,
		Points:      []config.CurvePoint{{TempC: 45, PWM: 10}, {TempC: 80, PWM: 100}},
	}
	// Run on CPU curve at 38C -> ~29%
	p1 := evalCurveWithSmoothing(cpuCurve, 38, st, 1.0)
	if p1 < 25 {
		t.Fatalf("expected CPU curve >= 25%%, got %d%%", p1)
	}
	// Switch to GPU curve at 36C (only 2C lower, < HysteresisC=3C). Must jump to 10%, not stay locked!
	p2 := evalCurveWithSmoothing(gpuCurve, 36, st, 1.0)
	if p2 != 10 {
		t.Fatalf("expected immediate drop to 10%% on curve switch, got %d%%", p2)
	}
}

func TestScaleEffectivePWMAndDetectEffMax(t *testing.T) {
	// nouveau Quadro K600 scenario: 10% = min RPM plateau (~2250), 40% = max RPM plateau (~5800)
	samples := []pwmSample{
		{30, 5200},
		{40, 5780},
		{50, 5810},
		{60, 5800},
		{80, 5805},
		{100, 5810},
	}
	effMax, maxRPM := detectEffMax(samples)
	if effMax != 40 || maxRPM != 5810 {
		t.Fatalf("expected effMax=40 maxRPM=5810, got effMax=%d maxRPM=%d", effMax, maxRPM)
	}
	if got := scaleEffectivePWM(0, 10, 40); got != 10 {
		t.Fatalf("expected 0%% -> 10%%, got %d%%", got)
	}
	if got := scaleEffectivePWM(50, 10, 40); got != 25 {
		t.Fatalf("expected 50%% -> 25%%, got %d%%", got)
	}
	if got := scaleEffectivePWM(100, 10, 40); got != 40 {
		t.Fatalf("expected 100%% -> 40%%, got %d%%", got)
	}
	// Default uncalibrated (0..100) must pass through untouched
	if got := scaleEffectivePWM(37, 0, 0); got != 37 {
		t.Fatalf("expected passthrough 37%%, got %d%%", got)
	}
}
