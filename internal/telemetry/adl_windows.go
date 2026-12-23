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
	adl2ODNFanGet     = adlDLL.NewProc("ADL2_OverdriveN_FanControl_Get")
	adl2ODNFanSet     = adlDLL.NewProc("ADL2_OverdriveN_FanControl_Set")
	adl2OD8CurGet     = adlDLL.NewProc("ADL2_Overdrive8_Current_Setting_Get")
	adl2OD8Set        = adlDLL.NewProc("ADL2_Overdrive8_Setting_Set")
	adl2OD6FanSet     = adlDLL.NewProc("ADL2_Overdrive6_FanSpeed_Set")
	adl2OD6FanReset   = adlDLL.NewProc("ADL2_Overdrive6_FanSpeed_Reset")
	adl2OD5FanSet     = adlDLL.NewProc("ADL2_Overdrive5_FanSpeed_Set")
	adl2OD5FanDefault = adlDLL.NewProc("ADL2_Overdrive5_FanSpeedToDefault_Set")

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

type adlODNFanControl struct {
	Mode               int32
	FanControlMode     int32
	CurrentFanSpeedMod int32
	CurrentFanSpeed    int32
	TargetFanSpeed     int32
	TargetTemperature  int32
	MinPerfClock       int32
	MinFanLimit        int32
}

type adlOD6FanSpeedValue struct {
	SpeedType int32 // 1 = percent
	FanSpeed  int32
	ExtData   int32
}

type adlFanSpeedValue struct {
	Size      int32
	SpeedType int32 // 1 = percent
	FanSpeed  int32
	Flags     int32
}

type adlOD8SingleSet struct {
	Value     int32
	Requested int32
	Reset     int32
}

type adlOD8SetSetting struct {
	Count int32
	Table [64]adlOD8SingleSet
}

type adlOD8CurrentSetting struct {
	Count int32
	Vals  [64]int32
}

// setAMDGPUFan sets AMD GPU fan to "auto" (Zero-RPM/driver default) or "manual" (pwmPct).
func setAMDGPUFan(mode string, pwmPct int) error {
	if err := adlDLL.Load(); err != nil {
		return err
	}
	var ctx uintptr
	r, _, _ := adl2MainCreate.Call(adlMallocCB, 0, uintptr(unsafe.Pointer(&ctx)))
	if r != 0 || ctx == 0 {
		return fmt.Errorf("adl2 create failed: %d", int32(r))
	}
	defer adl2MainDestroy.Call(ctx)

	var numAdapters int32
	r, _, _ = adl2NumAdapters.Call(ctx, uintptr(unsafe.Pointer(&numAdapters)))
	if r != 0 || numAdapters <= 0 {
		return fmt.Errorf("no adl adapters")
	}

	if pwmPct < 0 {
		pwmPct = 0
	}
	if pwmPct > 100 {
		pwmPct = 100
	}

	for i := int32(0); i < numAdapters; i++ {
		// 1. Try Overdrive 8 (RDNA1/2/3 e.g. RX 7600 XT)
		if adl2OD8CurGet.Find() == nil && adl2OD8Set.Find() == nil {
			cur := adlOD8CurrentSetting{Count: 64}
			if r, _, _ := adl2OD8CurGet.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&cur))); r == 0 {
				set := adlOD8SetSetting{Count: cur.Count}
				if set.Count <= 0 || set.Count > 64 {
					set.Count = 64
				}
				speedIndices := []int{20, 22, 24, 26, 28}
				if mode == "auto" {
					set.Table[15] = adlOD8SingleSet{Reset: 1}
					set.Table[19] = adlOD8SingleSet{Reset: 1}
					for _, idx := range speedIndices {
						set.Table[idx] = adlOD8SingleSet{Reset: 1}
					}
				} else {
					set.Table[15] = adlOD8SingleSet{Value: 0, Requested: 1}  // disable Zero-RPM
					set.Table[19] = adlOD8SingleSet{Value: 25, Requested: 1} // ensure Temp1 <= idle temp
					for _, idx := range speedIndices {
						set.Table[idx] = adlOD8SingleSet{Value: int32(pwmPct), Requested: 1}
					}
				}
				outCur := adlOD8CurrentSetting{Count: set.Count}
				if r2, _, _ := adl2OD8Set.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&set)), uintptr(unsafe.Pointer(&outCur))); r2 == 0 {
					return nil
				}
			}
		}

		// 2. Fallback: Overdrive N (Polaris/Vega)
		if adl2ODNFanGet.Find() == nil && adl2ODNFanSet.Find() == nil {
			var fc adlODNFanControl
			if r, _, _ := adl2ODNFanGet.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&fc))); r == 0 {
				if mode == "auto" {
					fc.Mode = 0
					fc.FanControlMode = 0
				} else {
					fc.Mode = 1
					fc.FanControlMode = 1
					fc.CurrentFanSpeedMod = 1
					fc.TargetFanSpeed = int32(pwmPct)
				}
				if r2, _, _ := adl2ODNFanSet.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&fc))); r2 == 0 {
					return nil
				}
			}
		}

		if mode == "auto" {
			if adl2OD6FanReset.Find() == nil {
				if r, _, _ := adl2OD6FanReset.Call(ctx, uintptr(i)); r == 0 {
					return nil
				}
			}
			if adl2OD5FanDefault.Find() == nil {
				if r, _, _ := adl2OD5FanDefault.Call(ctx, uintptr(i), 0); r == 0 {
					return nil
				}
			}
		} else {
			if adl2OD6FanSet.Find() == nil {
				v := adlOD6FanSpeedValue{SpeedType: 1, FanSpeed: int32(pwmPct)}
				if r, _, _ := adl2OD6FanSet.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&v))); r == 0 {
					return nil
				}
			}
			if adl2OD5FanSet.Find() == nil {
				v := adlFanSpeedValue{Size: int32(unsafe.Sizeof(adlFanSpeedValue{})), SpeedType: 1, FanSpeed: int32(pwmPct)}
				if r, _, _ := adl2OD5FanSet.Call(ctx, uintptr(i), 0, uintptr(unsafe.Pointer(&v))); r == 0 {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("gpu fan control not supported by active ADL Overdrive interface")
}
