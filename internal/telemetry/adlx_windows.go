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
	adlxDLL              = syscall.NewLazyDLL("amdadlx64.dll")
	adlxQueryFullVersion = adlxDLL.NewProc("ADLXQueryFullVersion")
	adlxInitialize       = adlxDLL.NewProc("ADLXInitialize")
	adlxTerminate        = adlxDLL.NewProc("ADLXTerminate")
)

func vtableCall(obj uintptr, index int, args ...uintptr) uintptr {
	vt := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vt + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	all := make([]uintptr, 0, 1+len(args))
	all = append(all, obj)
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

func releaseADLX(obj uintptr) {
	if obj != 0 {
		vtableCall(obj, 1) // IADLXInterface::Release
	}
}

// setADLXGPUFan sets AMD RDNA GPU fan using amdadlx64.dll (requires interactive user session).
func setADLXGPUFan(mode string, pwmPct int) error {
	if err := adlxDLL.Load(); err != nil {
		return err
	}
	var ver uint64
	if r, _, _ := adlxQueryFullVersion.Call(uintptr(unsafe.Pointer(&ver))); r != 0 {
		return fmt.Errorf("ADLXQueryFullVersion=%d", r)
	}
	var sys uintptr
	if r, _, _ := adlxInitialize.Call(uintptr(ver), uintptr(unsafe.Pointer(&sys))); r != 0 || sys == 0 {
		return fmt.Errorf("ADLXInitialize=%d", r)
	}
	defer adlxTerminate.Call()

	var gpuList, tuning uintptr
	if r := vtableCall(sys, 1, uintptr(unsafe.Pointer(&gpuList))); r != 0 || gpuList == 0 {
		return fmt.Errorf("GetGPUs=%d", r)
	}
	defer releaseADLX(gpuList)

	if r := vtableCall(sys, 8, uintptr(unsafe.Pointer(&tuning))); r != 0 || tuning == 0 {
		return fmt.Errorf("GetGPUTuningServices=%d", r)
	}
	defer releaseADLX(tuning)

	count := uint32(vtableCall(gpuList, 3)) // Size()
	for i := uint32(0); i < count; i++ {
		var gpu uintptr
		if r := vtableCall(gpuList, 5, uintptr(i), uintptr(unsafe.Pointer(&gpu))); r != 0 || gpu == 0 {
			continue
		}

		var sup uint8
		if r := vtableCall(tuning, 9, gpu, uintptr(unsafe.Pointer(&sup))); r != 0 || sup == 0 {
			releaseADLX(gpu)
			continue
		}

		var mft uintptr
		if r := vtableCall(tuning, 15, gpu, uintptr(unsafe.Pointer(&mft))); r != 0 || mft == 0 {
			releaseADLX(gpu)
			continue
		}

		if mode == "auto" {
			// Reset to driver Auto / Zero-RPM
			var zSup uint8
			if vtableCall(mft, 10, uintptr(unsafe.Pointer(&zSup))) == 0 && zSup != 0 {
				vtableCall(mft, 12, 1) // SetZeroRPMState(true)
			}
			// Also reset tuning via SetAutoTuning / SetFanTuningStates default?
			// Calling GetEmptyFanTuningStates or ResetToDefault on IADLXGPUTuningServices:
			var autoTuning uintptr
			if vtableCall(tuning, 11, gpu, uintptr(unsafe.Pointer(&autoTuning))) == 0 && autoTuning != 0 {
				// IADLXAutoTuning: 3=IsCurrentUndervoltGPU, ..., 6=StartUndervoltGPU, ..., 9=ResetToDefault
				vtableCall(autoTuning, 9)
				releaseADLX(autoTuning)
			}
			releaseADLX(mft)
			releaseADLX(gpu)
			return nil
		}

		// Manual mode: disable Zero-RPM, set all 5 fan curve states to pwmPct (25..100C)
		var zSup uint8
		if vtableCall(mft, 10, uintptr(unsafe.Pointer(&zSup))) == 0 && zSup != 0 {
			vtableCall(mft, 12, 0) // SetZeroRPMState(false)
		}

		var targetSup uint8
		if vtableCall(mft, 7, uintptr(unsafe.Pointer(&targetSup))) == 0 && targetSup != 0 {
			if r := vtableCall(mft, 9, uintptr(pwmPct)); r == 0 {
				releaseADLX(mft)
				releaseADLX(gpu)
				return nil
			}
		}

		var stateList uintptr
		if r := vtableCall(mft, 4, uintptr(unsafe.Pointer(&stateList))); r == 0 && stateList != 0 {
			sc := uint32(vtableCall(stateList, 3))
			for j := uint32(0); j < sc; j++ {
				var st uintptr
				if vtableCall(stateList, 5, uintptr(j), uintptr(unsafe.Pointer(&st))) == 0 && st != 0 {
					vtableCall(st, 4, uintptr(pwmPct)) // SetFanSpeed(pwmPct)
					releaseADLX(st)
				}
			}
			r2 := vtableCall(mft, 5, stateList) // SetFanTuningStates
			releaseADLX(stateList)
			releaseADLX(mft)
			releaseADLX(gpu)
			if r2 == 0 {
				return nil
			}
			return fmt.Errorf("SetFanTuningStates=%d", r2)
		}

		releaseADLX(mft)
		releaseADLX(gpu)
	}
	return fmt.Errorf("no ADLX manual fan tuning GPU found")
}
