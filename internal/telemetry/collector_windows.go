// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}

// CollectAll gathers guest sensors and individual GPU info on Windows
// across AMD, NVIDIA, Intel, and LibreHardwareMonitor/OpenHardwareMonitor.
func CollectAll() ([]SensorReading, []GPUInfo) {
	var out []SensorReading
	var gpus []GPUInfo
	hasGPUEdge := false

	// 1. Native AMD GPU telemetry via atiadlxx.dll if present.
	amdSensors, amdGPUs := collectAMDGPUTemps()
	for _, s := range amdSensors {
		if s.ID == "gpu_edge" {
			hasGPUEdge = true
		}
		out = append(out, s)
	}
	gpus = append(gpus, amdGPUs...)

	// 2. NVIDIA GPU telemetry via nvidia-smi (PATH or default NVSMI install dir).
	if nvCmd := findNvidiaSMI(); nvCmd != "" {
		if cmdOut, err := hiddenCmd(nvCmd, "--query-gpu=name,temperature.gpu,fan.speed", "--format=csv,noheader,nounits").Output(); err == nil {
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
	}

	// 3. Query physical GPU names from WMI + LibreHardwareMonitor/OpenHardwareMonitor if running.
	psScript := `
$gpuNames = @()
try {
  $gpuNames = @(Get-CimInstance Win32_VideoController -ErrorAction Stop | Where-Object { $_.Name -notmatch 'Virtual|Microsoft Basic|QXL|Red Hat' } | Select-Object -ExpandProperty Name)
} catch {}
$sensors = @()
foreach ($ns in @('root\LibreHardwareMonitor','root\OpenHardwareMonitor')) {
  try {
    $items = Get-CimInstance -Namespace $ns -ClassName Sensor -Filter "SensorType='Temperature'" -ErrorAction Stop
    foreach ($i in $items) {
      $sensors += [PSCustomObject]@{ id = ($i.Identifier -replace '[^a-zA-Z0-9_]','_'); label = $i.Name; temp_c = [double]$i.Value }
    }
    if ($sensors.Count -gt 0) { break }
  } catch {}
}
if ($sensors.Count -eq 0) {
  try {
    $tz = Get-CimInstance -Namespace root\WMI -ClassName MSAcpi_ThermalZoneTemperature -ErrorAction Stop
    $idx = 0
    foreach ($z in $tz) {
      $c = [math]::Round(($z.CurrentTemperature / 10.0) - 273.15, 1)
      $sensors += [PSCustomObject]@{ id = "acpi_tz_$idx"; label = "Thermal Zone $idx"; temp_c = $c }
      $idx++
    }
  } catch {}
}
[PSCustomObject]@{ gpu_names = $gpuNames; sensors = $sensors } | ConvertTo-Json -Compress -Depth 4
`
	if raw, err := hiddenCmd("powershell", "-NoProfile", "-NonInteractive", "-Command", psScript).Output(); err == nil {
		var psRes struct {
			GPUNames []string        `json:"gpu_names"`
			Sensors  []SensorReading `json:"sensors"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &psRes) == nil {
			if len(psRes.GPUNames) > 0 && len(gpus) > 0 && gpus[0].Vendor == "AMD" {
				gpus[0].Name = psRes.GPUNames[0]
			}
			for _, s := range psRes.Sensors {
				if !hasGPUEdge && strings.Contains(strings.ToLower(s.Label), "gpu") &&
					(strings.Contains(strings.ToLower(s.Label), "core") || strings.Contains(strings.ToLower(s.Label), "edge")) {
					s.ID = "gpu_edge"
					hasGPUEdge = true
					if len(gpus) == 0 {
						name := "GPU"
						if len(psRes.GPUNames) > 0 {
							name = psRes.GPUNames[0]
						}
						gpus = append(gpus, GPUInfo{ID: "gpu0", Name: name, Vendor: "Unknown", TempEdgeC: s.TempC})
					}
				}
				out = append(out, s)
			}
		}
	}

	for i := range gpus {
		describeFanControl(&gpus[i])
	}
	return out, gpus
}

func describeFanControl(g *GPUInfo) {
	switch {
	case strings.HasPrefix(g.ID, "nv"):
		i, _ := strconv.Atoi(strings.TrimPrefix(g.ID, "nv"))
		if _, fans, err := nvidiaFans(i); err != nil {
			g.setControl(false, err.Error())
		} else {
			g.setControl(true, fmt.Sprintf("%d fan(s), NVML", fans))
		}
	case g.Vendor == "AMD":
		if _, err := getADLXSystem(); err != nil {
			g.setControl(false, "the AMD driver only allows fan control from a signed-in desktop session")
		} else {
			g.setControl(true, "AMD ADLX")
		}
	default:
		g.setControl(false, "no supported fan control interface")
	}
}

func CollectSensors() []SensorReading {
	s, _ := CollectAll()
	return s
}

// ApplyGPUFan applies an onboard GPU fan directive ("auto" or "manual" with pwmPct).
func ApplyGPUFan(gpuID, mode string, pwmPct int) error {
	if index, ok := strings.CutPrefix(gpuID, "nv"); ok {
		i, err := strconv.Atoi(index)
		if err != nil {
			return fmt.Errorf("unknown GPU %q", gpuID)
		}
		return setNVIDIAFan(i, mode, pwmPct)
	}
	if err := setADLXGPUFan(mode, pwmPct); err != nil {
		if err2 := setAMDGPUFan(mode, pwmPct); err2 != nil {
			return fmt.Errorf("adlx: %v; adl2: %w", err, err2)
		}
		return nil
	}
	return nil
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
