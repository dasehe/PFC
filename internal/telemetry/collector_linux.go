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

// CollectSensors gathers guest GPU and CPU temperatures on Linux.
func CollectSensors() []SensorReading {
	var out []SensorReading
	mgr := hwmon.NewManager(hwmon.DefaultBaseDir)
	if snap, err := mgr.Discover(); err == nil {
		for _, t := range snap.Temps {
			out = append(out, SensorReading{
				ID:    t.Driver + "_temp" + strconv.Itoa(t.Channel),
				Label: t.Label,
				TempC: t.TempC,
			})
		}
	}

	if cmdOut, err := exec.Command("nvidia-smi", "--query-gpu=temperature.gpu", "--format=csv,noheader,nounits").Output(); err == nil {
		for i, line := range strings.Split(strings.TrimSpace(string(cmdOut)), "\n") {
			if v, err := strconv.ParseFloat(strings.TrimSpace(line), 64); err == nil {
				out = append(out, SensorReading{
					ID:    "nvidia_gpu" + strconv.Itoa(i),
					Label: "NVIDIA GPU " + strconv.Itoa(i),
					TempC: v,
				})
			}
		}
	}
	return out
}
