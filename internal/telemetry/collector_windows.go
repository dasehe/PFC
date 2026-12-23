// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// CollectSensors gathers guest GPU and thermal temperatures on Windows
// across AMD, NVIDIA, Intel, and LibreHardwareMonitor/OpenHardwareMonitor.
func CollectSensors() []SensorReading {
	var out []SensorReading
	hasGPUEdge := false

	// 1. Native AMD GPU temperature via atiadlxx.dll if present.
	for _, s := range collectAMDGPUTemps() {
		if s.ID == "gpu_edge" {
			hasGPUEdge = true
		}
		out = append(out, s)
	}

	// 2. NVIDIA GPU temperature via nvidia-smi (PATH or default NVSMI install dir).
	if nvCmd := findNvidiaSMI(); nvCmd != "" {
		if cmdOut, err := exec.Command(nvCmd, "--query-gpu=temperature.gpu", "--format=csv,noheader,nounits").Output(); err == nil {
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
	}

	// 3. LibreHardwareMonitor / OpenHardwareMonitor WMI (covers Intel Arc, motherboards, NVMe, etc.)
	// or fallback to ACPI thermal zones.
	psScript := `
$res = @()
foreach ($ns in @('root\LibreHardwareMonitor','root\OpenHardwareMonitor')) {
  try {
    $items = Get-CimInstance -Namespace $ns -ClassName Sensor -Filter "SensorType='Temperature'" -ErrorAction Stop
    foreach ($i in $items) {
      $res += [PSCustomObject]@{ id = ($i.Identifier -replace '[^a-zA-Z0-9_]','_'); label = $i.Name; temp_c = [double]$i.Value }
    }
    if ($res.Count -gt 0) { break }
  } catch {}
}
if ($res.Count -eq 0) {
  try {
    $tz = Get-CimInstance -Namespace root\WMI -ClassName MSAcpi_ThermalZoneTemperature -ErrorAction Stop
    $idx = 0
    foreach ($z in $tz) {
      $c = [math]::Round(($z.CurrentTemperature / 10.0) - 273.15, 1)
      $res += [PSCustomObject]@{ id = "acpi_tz_$idx"; label = "Thermal Zone $idx"; temp_c = $c }
      $idx++
    }
  } catch {}
}
$res | ConvertTo-Json -Compress
`
	if raw, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", psScript).Output(); err == nil {
		trimmed := strings.TrimSpace(string(raw))
		var list []SensorReading
		if strings.HasPrefix(trimmed, "[") {
			_ = json.Unmarshal([]byte(trimmed), &list)
		} else if strings.HasPrefix(trimmed, "{") {
			var single SensorReading
			if json.Unmarshal([]byte(trimmed), &single) == nil {
				list = append(list, single)
			}
		}
		for _, s := range list {
			if !hasGPUEdge && strings.Contains(strings.ToLower(s.Label), "gpu") &&
				(strings.Contains(strings.ToLower(s.Label), "core") || strings.Contains(strings.ToLower(s.Label), "edge")) {
				s.ID = "gpu_edge"
				hasGPUEdge = true
			}
			out = append(out, s)
		}
	}

	return out
}

func findNvidiaSMI() string {
	if p, err := exec.LookPath("nvidia-smi.exe"); err == nil {
		return p
	}
	for _, candidate := range []string{
		`C:\Program Files\NVIDIA Corporation\NVSMI\nvidia-smi.exe`,
		`C:\Windows\System32\nvidia-smi.exe`,
	} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}
