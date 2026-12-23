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
	adlxDLL              = syscall.NewLazyDLL("amdadlx64.dll")
	adlxQueryFullVersion = adlxDLL.NewProc("ADLXQueryFullVersion")
	adlxInitialize       = adlxDLL.NewProc("ADLXInitialize")

	adlxOnce    sync.Once
	adlxSys     uintptr
	adlxInitErr error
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

func getADLXSystem() (uintptr, error) {
	adlxOnce.Do(func() {
		if err := adlxDLL.Load(); err != nil {
			adlxInitErr = err
			return
		}
		var ver uint64
		if r, _, _ := adlxQueryFullVersion.Call(uintptr(unsafe.Pointer(&ver))); r != 0 {
			adlxInitErr = fmt.Errorf("ADLXQueryFullVersion=%d", int32(r))
			return
		}
		var sys uintptr
		if r, _, _ := adlxInitialize.Call(uintptr(ver), uintptr(unsafe.Pointer(&sys))); r != 0 || sys == 0 {
			adlxInitErr = fmt.Errorf("ADLXInitialize=%d", int32(r))
			return
		}
		adlxSys = sys
	})
	return adlxSys, adlxInitErr
}

// setADLXGPUFan sets AMD RDNA GPU fan using amdadlx64.dll (requires interactive user session).
func setADLXGPUFan(mode string, pwmPct int) error {
	sys, err := getADLXSystem()
	if err != nil {
		return err
	}

	var gpuList, tuning uintptr
	if r := vtableCall(sys, 1, uintptr(unsafe.Pointer(&gpuList))); r != 0 || gpuList == 0 {
		return fmt.Errorf("GetGPUs=%d", int32(r))
	}
	defer releaseADLX(gpuList)

	if r := vtableCall(sys, 8, uintptr(unsafe.Pointer(&tuning))); r != 0 || tuning == 0 {
		return fmt.Errorf("GetGPUTuningServices=%d", int32(r))
	}
	defer releaseADLX(tuning)

	count := uint32(vtableCall(gpuList, 3))
	if count == 0 {
		return fmt.Errorf("adlx gpuCount=0")
	}

	for i := uint32(0); i < count; i++ {
		var gpu uintptr
		if r := vtableCall(gpuList, 11, uintptr(i), uintptr(unsafe.Pointer(&gpu))); r != 0 || gpu == 0 {
			return fmt.Errorf("gpuList.At(11) r=%d gpu=%x", int32(r), gpu)
		}

		// Try IsSupportedManualFanTuning -> GetManualFanTuning
		var mft uintptr
		for _, pair := range [][2]int{{10, 16}, {11, 17}, {9, 15}} {
			var sup uint8
			r1 := vtableCall(tuning, pair[0], gpu, uintptr(unsafe.Pointer(&sup)))
			if r1 == 0 && sup != 0 {
				var cand uintptr
				r2 := vtableCall(tuning, pair[1], gpu, uintptr(unsafe.Pointer(&cand)))
				if r2 == 0 && cand != 0 {
					mft = cand
					break
				}
			}
		}
		if mft == 0 {
			// Direct fallback: try GetManualFanTuning(16) or (15) without IsSupported check
			for _, idx := range []int{16, 15, 17} {
				var cand uintptr
				if vtableCall(tuning, idx, gpu, uintptr(unsafe.Pointer(&cand))) == 0 && cand != 0 {
					mft = cand
					break
				}
			}
		}
		if mft == 0 {
			var dbg string
			for idx := 6; idx <= 11; idx++ {
				var sup uint8
				r := vtableCall(tuning, idx, gpu, uintptr(unsafe.Pointer(&sup)))
				dbg += fmt.Sprintf("%d:(r=%d,s=%d) ", idx, int32(r), sup)
			}
			for idx := 12; idx <= 17; idx++ {
				var cand uintptr
				r := vtableCall(tuning, idx, gpu, uintptr(unsafe.Pointer(&cand)))
				dbg += fmt.Sprintf("g%d:(r=%d,p=%x) ", idx, int32(r), cand)
				if cand != 0 {
					releaseADLX(cand)
				}
			}
			releaseADLX(gpu)
			return fmt.Errorf("adlx tuning probe: %s", dbg)
		}

		if mode == "auto" {
			var zSup uint8
			if vtableCall(mft, 10, uintptr(unsafe.Pointer(&zSup))) == 0 && zSup != 0 {
				vtableCall(mft, 12, 1) // SetZeroRPMState(true)
			}
			// ResetToFactory on IADLXGPUTuningServices (index 5)
			vtableCall(tuning, 5)
			releaseADLX(mft)
			releaseADLX(gpu)
			return nil
		}

		var zSup uint8
		if vtableCall(mft, 10, uintptr(unsafe.Pointer(&zSup))) == 0 && zSup != 0 {
			vtableCall(mft, 12, 0) // SetZeroRPMState(false)
		}

		var stateList uintptr
		if r := vtableCall(mft, 4, uintptr(unsafe.Pointer(&stateList))); r == 0 && stateList != 0 {
			sc := uint32(vtableCall(stateList, 3))
			temps := []int{25, 45, 60, 75, 90}
			for j := uint32(0); j < sc; j++ {
				var st uintptr
				if vtableCall(stateList, 11, uintptr(j), uintptr(unsafe.Pointer(&st))) == 0 && st != 0 {
					sp := pwmPct
					if sp < 100 && int(j) > 0 && sp+int(j) <= 100 {
						sp = sp + int(j)
					}
					vtableCall(st, 4, uintptr(sp))
					if int(j) < len(temps) {
						vtableCall(st, 6, uintptr(temps[j]))
					}
				}
			}
			r2 := vtableCall(mft, 5, stateList)
			if r2 == 0 {
				return nil
			}
			return fmt.Errorf("SetFanTuningStates=%d (sc=%d)", int32(r2), sc)
		}

		releaseADLX(mft)
		releaseADLX(gpu)
	}
	return fmt.Errorf("no ADLX manual fan tuning GPU found (count=%d)", count)
}
