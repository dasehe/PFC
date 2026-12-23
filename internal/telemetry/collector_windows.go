// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
)

// CollectSensors gathers guest GPU and thermal zone temperatures on Windows
// without external CGo dependencies.
func CollectSensors() []SensorReading {
	var out []SensorReading

	// 1. Try LibreHardwareMonitor / OpenHardwareMonitor WMI if running.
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
		if strings.HasPrefix(trimmed, "[") {
			var list []SensorReading
			if json.Unmarshal([]byte(trimmed), &list) == nil {
				out = append(out, list...)
			}
		} else if strings.HasPrefix(trimmed, "{") {
			var single SensorReading
			if json.Unmarshal([]byte(trimmed), &single) == nil {
				out = append(out, single)
			}
		}
	}

	// 2. Native AMD GPU temperature via atiadlxx.dll if present.
	out = append(out, collectAMDGPUTemps()...)

	// 3. Fallback / supplement with nvidia-smi if available.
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
