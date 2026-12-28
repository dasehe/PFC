// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build linux

package telemetry

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

	if cmdOut, err := exec.Command("nvidia-smi", "--query-gpu=name,temperature.gpu,fan.speed,utilization.gpu,power.draw", "--format=csv,noheader,nounits").Output(); err == nil {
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
			if len(parts) >= 4 {
				last := &gpus[len(gpus)-1]
				last.LoadPct, last.PowerW = smiLoad(parts[3:])
			}
		}
	}
	for i := range gpus {
		if f, ok := hwmonFan(strings.TrimRight(gpus[i].ID, "0123456789")); ok {
			gpus[i].FanRPM, gpus[i].FanPct = f.RPM, f.PWM*100/255
		}
		if gpus[i].LoadPct == nil && strings.HasPrefix(gpus[i].ID, "amdgpu") {
			if cards, _ := pathGlob("/sys/class/drm/card*/device"); len(cards) > 0 {
				for _, c := range cards {
					if load, w := amdLoad(c); load != nil {
						gpus[i].LoadPct, gpus[i].PowerW = load, w
						break
					}
				}
			}
		}
		gpus[i].setControl(describeFanControl(gpus[i].ID))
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

func amdCurvePath() string {
	m, _ := filepath.Glob("/sys/class/drm/card*/device/gpu_od/fan_ctrl/fan_curve")
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

// hwmonFan returns the writable fan channel of a GPU driver.
func hwmonFan(driver string) (hwmon.FanChannel, bool) {
	if snap, err := gpuFans().Discover(); err == nil {
		for _, f := range snap.Fans {
			if f.Driver == driver && f.PWMChannel > 0 {
				return f, true
			}
		}
	}
	return hwmon.FanChannel{}, false
}

// pwmWritable probes once: RDNA3 exposes pwm1 but rejects every write.
var pwmWritable = sync.OnceValue(func() bool {
	f, ok := hwmonFan("amdgpu")
	if !ok {
		return false
	}
	m := gpuFans()
	err := m.SetPWMPercent(f.Driver, f.DevicePath, f.PWMChannel, max(f.PWM*100/255, 30))
	_ = m.RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel)
	return err == nil
})

var nvmlFans sync.Map // GPU index -> fan count or error

func describeFanControl(id string) (bool, string) {
	switch {
	case strings.HasPrefix(id, "nv"):
		i, _ := strconv.Atoi(strings.TrimPrefix(id, "nv"))
		v, ok := nvmlFans.Load(i)
		if !ok {
			out, err := nvml(i, "probe")
			if err != nil {
				return false, "NVML not usable: " + err.Error()
			}
			v = out
			nvmlFans.Store(i, v)
		}
		if v.(string) == "0" {
			return false, "the card reports no controllable fan"
		}
		return true, v.(string) + " fan(s), NVML"
	case strings.HasPrefix(id, "amdgpu"):
		if amdCurvePath() != "" {
			return true, "amdgpu fan curve"
		}
		if pwmWritable() {
			return true, "hwmon"
		}
		return false, "this card needs the amdgpu overdrive feature: run the installer again and reboot the guest"
	default:
		if _, ok := hwmonFan(strings.TrimRight(id, "0123456789")); ok {
			return true, "hwmon"
		}
		return false, "no writable fan interface in this guest"
	}
}

// ApplyGPUFan applies a GPU fan directive on Linux.
func ApplyGPUFan(gpuID, mode string, pwmPct int) error {
	if index, ok := strings.CutPrefix(gpuID, "nv"); ok {
		i, err := strconv.Atoi(index)
		if err != nil {
			return fmt.Errorf("unknown GPU %q", gpuID)
		}
		action := "auto"
		if mode != "auto" {
			action = strconv.Itoa(pwmPct)
		}
		_, err = nvml(i, action)
		return err
	}
	driver := strings.TrimRight(gpuID, "0123456789")
	if path := amdCurvePath(); driver == "amdgpu" && path != "" {
		err := applyAMDCurve(path, mode, pwmPct)
		if f, ok := hwmonFan(driver); ok && mode == "auto" && err == nil {
			// Without this the fan stays at its last speed after the curve reset.
			err = os.WriteFile(filepath.Join(f.HwmonDir, fmt.Sprintf("pwm%d_enable", f.PWMChannel)), []byte("2"), 0o644)
		}
		return err
	}
	f, ok := hwmonFan(driver)
	if !ok {
		return fmt.Errorf("%s: no writable fan interface", gpuID)
	}
	if mode == "auto" {
		return gpuFans().RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel)
	}
	return gpuFans().SetPWMPercent(f.Driver, f.DevicePath, f.PWMChannel, pwmPct)
}
