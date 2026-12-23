// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build linux

package telemetry

import (
	"os/exec"
	"strconv"
	"strings"

	"github.com/dasehe/pfc/internal/hwmon"
)

// CollectSensors gathers guest GPU and CPU temperatures on Linux across
// AMD (amdgpu/k10temp), Intel (i915/xe/coretemp), and NVIDIA (nvidia-smi/nouveau).
func CollectSensors() []SensorReading {
	var out []SensorReading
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

	if cmdOut, err := exec.Command("nvidia-smi", "--query-gpu=temperature.gpu", "--format=csv,noheader,nounits").Output(); err == nil {
		for i, line := range strings.Split(strings.TrimSpace(string(cmdOut)), "\n") {
			if v, err := strconv.ParseFloat(strings.TrimSpace(line), 64); err == nil {
				id := "nvidia_gpu" + strconv.Itoa(i)
				if i == 0 && !hasGPUEdge {
					id = "gpu_edge"
					hasGPUEdge = true
				}
				out = append(out, SensorReading{
					ID:    id,
					Label: "NVIDIA GPU " + strconv.Itoa(i),
					TempC: v,
				})
			}
		}
	}
	return out
}
