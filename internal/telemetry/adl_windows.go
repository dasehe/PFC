// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	procGlobAlloc = kernel32.NewProc("GlobalAlloc")

	adlDLL            = syscall.NewLazyDLL("atiadlxx.dll")
	adl2MainCreate    = adlDLL.NewProc("ADL2_Main_Control_Create")
	adl2MainDestroy   = adlDLL.NewProc("ADL2_Main_Control_Destroy")
	adl2NumAdapters   = adlDLL.NewProc("ADL2_Adapter_NumberOfAdapters_Get")
	adl2PMLogDataGet  = adlDLL.NewProc("ADL2_New_QueryPMLogData_Get")
	adl2ODNTempGet    = adlDLL.NewProc("ADL2_OverdriveN_Temperature_Get")
	adl2OD5TempGet    = adlDLL.NewProc("ADL2_Overdrive5_Temperature_Get")

	adlMallocCB = syscall.NewCallback(func(size int32) uintptr {
		ptr, _, _ := procGlobAlloc.Call(0x0040, uintptr(size))
		return ptr
	})
)

type adlTemperature struct {
	Size        int32
	Temperature int32
}

type adlSingleSensorData struct {
	Supported int32
	Value     int32
}

type adlPMLogDataOutput struct {
	Size    int32
	Sensors [256]adlSingleSensorData
}

const (
	adlPMLogTempEdge    = 8
	adlPMLogFanRPM      = 14
	adlPMLogFanPct      = 15
	adlPMLogTempHotspot = 27
)

// collectAMDGPUTemps reads GPU temperatures and fan telemetry via atiadlxx.dll (AMD Adrenalin).
func collectAMDGPUTemps() ([]SensorReading, []GPUInfo) {
	if err := adlDLL.Load(); err != nil {
		return nil, nil
	}
	var ctx uintptr
	// 0 = enumerate all adapters (required when running in Windows Session 0 as SYSTEM)
	r, _, _ := adl2MainCreate.Call(adlMallocCB, 0, uintptr(unsafe.Pointer(&ctx)))
	if r != 0 || ctx == 0 {
		return nil, nil
	}
	defer adl2MainDestroy.Call(ctx)

	var numAdapters int32
	r, _, _ = adl2NumAdapters.Call(ctx, uintptr(unsafe.Pointer(&numAdapters)))
	if r != 0 || numAdapters <= 0 {
		return nil, nil
	}

	var out []SensorReading
	var gpus []GPUInfo
	for i := int32(0); i < numAdapters; i++ {
		if adl2PMLogDataGet.Find() == nil {
			var pm adlPMLogDataOutput
			pm.Size = int32(unsafe.Sizeof(pm))
			r, _, _ := adl2PMLogDataGet.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&pm)))
			if r == 0 {
				edge := pm.Sensors[adlPMLogTempEdge]
				if edge.Supported != 0 && edge.Value > 0 && edge.Value < 150 {
					out = append(out, SensorReading{
						ID:    "gpu_edge",
						Label: "AMD GPU Edge",
						TempC: float64(edge.Value),
					})
					gpu := GPUInfo{
						ID:        "gpu0",
						Name:      "AMD Radeon GPU",
						Vendor:    "AMD",
						TempEdgeC: float64(edge.Value),
					}
					hs := pm.Sensors[adlPMLogTempHotspot]
					if hs.Supported != 0 && hs.Value > 0 && hs.Value < 150 {
						gpu.TempHotspotC = float64(hs.Value)
						out = append(out, SensorReading{
							ID:    "gpu_hotspot",
							Label: "AMD GPU Hotspot",
							TempC: float64(hs.Value),
						})
					}
					if fRPM := pm.Sensors[adlPMLogFanRPM]; fRPM.Supported != 0 && fRPM.Value >= 0 {
						gpu.FanRPM = int(fRPM.Value)
					}
					if fPct := pm.Sensors[adlPMLogFanPct]; fPct.Supported != 0 && fPct.Value >= 0 {
						gpu.FanPct = int(fPct.Value)
					}
					gpus = append(gpus, gpu)
					return out, gpus
				}
			}
		}

		var tempMilli int32
		ok := false
		if adl2ODNTempGet.Find() == nil {
			r, _, _ := adl2ODNTempGet.Call(ctx, uintptr(i), 1, uintptr(unsafe.Pointer(&tempMilli)))
			if r == 0 && tempMilli > 0 && tempMilli < 150000 {
				ok = true
			}
		}
		if !ok && adl2OD5TempGet.Find() == nil {
			t := adlTemperature{Size: int32(unsafe.Sizeof(adlTemperature{}))}
			r, _, _ := adl2OD5TempGet.Call(ctx, uintptr(i), 0, uintptr(unsafe.Pointer(&t)))
			if r == 0 && t.Temperature > 0 && t.Temperature < 150000 {
				tempMilli = t.Temperature
				ok = true
			}
		}
		if ok {
			tempC := float64(tempMilli) / 1000.0
			out = append(out, SensorReading{
				ID:    fmt.Sprintf("gpu_edge_%d", len(out)),
				Label: "AMD GPU Edge",
				TempC: tempC,
			})
			if len(out) == 1 {
				out[0].ID = "gpu_edge"
			}
			gpus = append(gpus, GPUInfo{
				ID:        "gpu0",
				Name:      "AMD Radeon GPU",
				Vendor:    "AMD",
				TempEdgeC: tempC,
			})
			return out, gpus
		}
	}
	return out, gpus
}
