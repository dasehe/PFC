// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	procGlobAlloc = kernel32.NewProc("GlobalAlloc")

	adlDLL               = syscall.NewLazyDLL("atiadlxx.dll")
	adl2MainCreate       = adlDLL.NewProc("ADL2_Main_Control_Create")
	adl2MainDestroy      = adlDLL.NewProc("ADL2_Main_Control_Destroy")
	adl2NumAdapters      = adlDLL.NewProc("ADL2_Adapter_NumberOfAdapters_Get")
	adl2ODNTempGet       = adlDLL.NewProc("ADL2_OverdriveN_Temperature_Get")
	adl2OD5TempGet       = adlDLL.NewProc("ADL2_Overdrive5_Temperature_Get")

	adlMallocOnce sync.Once
	adlMallocCB   uintptr
)

type adlTemperature struct {
	Size        int32
	Temperature int32
}

func getADLMalloc() uintptr {
	adlMallocOnce.Do(func() {
		adlMallocCB = syscall.NewCallback(func(size int32) uintptr {
			ptr, _, _ := procGlobAlloc.Call(0x0040, uintptr(size))
			return ptr
		})
	})
	return adlMallocCB
}

// collectAMDGPUTemps reads GPU edge temperatures via atiadlxx.dll (AMD Adrenalin).
func collectAMDGPUTemps() []SensorReading {
	if err := adlDLL.Load(); err != nil {
		return nil
	}
	var ctx uintptr
	r, _, _ := adl2MainCreate.Call(getADLMalloc(), 1, uintptr(unsafe.Pointer(&ctx)))
	if r != 0 || ctx == 0 {
		return nil
	}
	defer adl2MainDestroy.Call(ctx)

	var numAdapters int32
	r, _, _ = adl2NumAdapters.Call(ctx, uintptr(unsafe.Pointer(&numAdapters)))
	if r != 0 || numAdapters <= 0 {
		return nil
	}

	var out []SensorReading
	seen := map[int32]bool{}
	for i := int32(0); i < numAdapters; i++ {
		if seen[i] {
			continue
		}
		var tempMilli int32
		ok := false

		if adl2ODNTempGet.Find() == nil {
			// iTemperatureType = 1 (GPU Edge temperature in millidegrees C)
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
			seen[i] = true
			id := "gpu_edge"
			label := "AMD GPU Edge"
			if len(out) > 0 {
				id = fmt.Sprintf("gpu_edge_%d", len(out))
				label = fmt.Sprintf("AMD GPU %d Edge", len(out))
			}
			out = append(out, SensorReading{
				ID:    id,
				Label: label,
				TempC: float64(tempMilli) / 1000.0,
			})
			break // primary GPU adapter reported once (ADL exposes multiple display heads per GPU)
		}
	}
	return out
}
