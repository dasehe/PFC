// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build linux

package telemetry

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/dasehe/pfc/internal/hwmon"
)

// CollectAll gathers guest sensors and individual GPU info on Linux across
// AMD (amdgpu/k10temp), Intel (i915/xe/coretemp), and NVIDIA (nvidia-smi/nouveau).
func CollectAll() ([]SensorReading, []GPUInfo) {
	var out []SensorReading
	var gpus []GPUInfo
	hasGPUEdge := false
	hasCPU := false

	mgr := hwmon.NewManager(hwmon.DefaultBaseDir)
	if snap, err := mgr.Discover(); err == nil {
		for _, t := range snap.Temps {
			id := t.Driver + "_temp" + strconv.Itoa(t.Channel)
			if !hasGPUEdge && (t.Driver == "amdgpu" || t.Driver == "nouveau" || t.Driver == "i915" || t.Driver == "xe") &&
				(strings.Contains(strings.ToLower(t.Label), "edge") || t.Channel == 1) {
				id = "gpu_edge"
				hasGPUEdge = true
				gpus = append(gpus, GPUInfo{
					ID:        t.Driver + "0",
					Name:      strings.ToUpper(t.Driver) + " GPU",
					Vendor:    t.Driver,
					TempEdgeC: t.TempC,
				})
			} else if !hasCPU && (t.Driver == "k10temp" || t.Driver == "coretemp" || t.Driver == "zenpower") && t.Channel == 1 {
				id = "cpu_temp"
				hasCPU = true
			}
			out = append(out, SensorReading{
				ID:    id,
				Label: t.Label,
				TempC: t.TempC,
			})
		}
	}

	if cmdOut, err := exec.Command("nvidia-smi", "--query-gpu=name,temperature.gpu,fan.speed", "--format=csv,noheader,nounits").Output(); err == nil {
		for i, line := range strings.Split(strings.TrimSpace(string(cmdOut)), "\n") {
			parts := strings.Split(line, ",")
			if len(parts) < 2 {
				continue
			}
			name := strings.TrimSpace(parts[0])
			temp, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			if err != nil {
				continue
			}
			fanPct := 0
			if len(parts) >= 3 {
				fanPct, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
			}
			id := "nvidia_gpu" + strconv.Itoa(i)
			if i == 0 && !hasGPUEdge {
				id = "gpu_edge"
				hasGPUEdge = true
			}
			out = append(out, SensorReading{ID: id, Label: name, TempC: temp})
			gpus = append(gpus, GPUInfo{
				ID:        "nv" + strconv.Itoa(i),
				Name:      name,
				Vendor:    "NVIDIA",
				TempEdgeC: temp,
				FanPct:    fanPct,
			})
		}
	}
	controllable := false
	if snap, err := gpuFans().Discover(); err == nil {
		for _, f := range snap.Fans {
			controllable = controllable || ((f.Driver == "amdgpu" || f.Driver == "nouveau") && f.PWMChannel > 0)
		}
	}
	for i := range gpus {
		if controllable && gpus[i].Vendor != "NVIDIA" {
			gpus[i].setControl(true, "hwmon")
		} else {
			gpus[i].setControl(false, "no writable fan interface in this guest")
		}
	}
	return out, gpus
}

func CollectSensors() []SensorReading {
	s, _ := CollectAll()
	return s
}

// gpuFans lives as long as the agent so it remembers the mode to restore.
var gpuFans = sync.OnceValue(func() *hwmon.Manager {
	m := hwmon.NewManager(hwmon.DefaultBaseDir)
	_ = m.SetStatePath("/run/pfc/agent_pwm.json")
	return m
})

// ApplyGPUFan applies an onboard GPU fan directive on Linux via hwmon.
func ApplyGPUFan(gpuID, mode string, pwmPct int) error {
	mgr := gpuFans()
	snap, err := mgr.Discover()
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range snap.Fans {
		if (f.Driver != "amdgpu" && f.Driver != "nouveau") || f.PWMChannel <= 0 {
			continue
		}
		if mode == "auto" {
			errs = append(errs, mgr.RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel))
		} else {
			errs = append(errs, mgr.SetPWMPercent(f.Driver, f.DevicePath, f.PWMChannel, pwmPct))
		}
	}
	return errors.Join(errs...)
}
