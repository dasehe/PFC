// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// NVML is the supported way to drive NVIDIA fans; the DLL ships with the driver.
var (
	nvmlDLL        = syscall.NewLazyDLL("nvml.dll")
	nvmlInit       = nvmlDLL.NewProc("nvmlInit_v2")
	nvmlHandle     = nvmlDLL.NewProc("nvmlDeviceGetHandleByIndex_v2")
	nvmlNumFans    = nvmlDLL.NewProc("nvmlDeviceGetNumFans")
	nvmlSetFan     = nvmlDLL.NewProc("nvmlDeviceSetFanSpeed_v2")
	nvmlDefaultFan = nvmlDLL.NewProc("nvmlDeviceSetDefaultFanSpeed_v2")
	nvmlCount      = nvmlDLL.NewProc("nvmlDeviceGetCount_v2")
	nvmlOnce       sync.Once
	nvmlErr        error
)

func nvmlReady() error {
	nvmlOnce.Do(func() {
		if nvmlDLL.Load() != nil { // some drivers only leave it in NVSMI
			nvmlDLL.Name = os.Getenv("ProgramFiles") + `\NVIDIA Corporation\NVSMI\nvml.dll`
		}
		for _, p := range []*syscall.LazyProc{nvmlInit, nvmlHandle, nvmlNumFans, nvmlSetFan, nvmlDefaultFan, nvmlCount} {
			if err := p.Find(); err != nil {
				nvmlErr = err
				return
			}
		}
		if r, _, _ := nvmlInit.Call(); r != 0 {
			nvmlErr = fmt.Errorf("nvmlInit=%d", r)
		}
	})
	return nvmlErr
}

// nvidiaFans returns the device handle and its fan count.
func nvidiaFans(index int) (handle uintptr, fans uint32, err error) {
	if err := nvmlReady(); err != nil {
		return 0, 0, err
	}
	if r, _, _ := nvmlHandle.Call(uintptr(index), uintptr(unsafe.Pointer(&handle))); r != 0 {
		return 0, 0, fmt.Errorf("nvml device %d: error %d", index, r)
	}
	if r, _, _ := nvmlNumFans.Call(handle, uintptr(unsafe.Pointer(&fans))); r != 0 || fans == 0 {
		return 0, 0, fmt.Errorf("nvml device %d has no controllable fan (error %d)", index, r)
	}
	return handle, fans, nil
}

func setNVIDIAFan(index int, mode string, pct int) error {
	handle, fans, err := nvidiaFans(index)
	if err != nil {
		return err
	}
	for f := uint32(0); f < fans; f++ {
		var r uintptr
		if mode == "auto" {
			r, _, _ = nvmlDefaultFan.Call(handle, uintptr(f))
		} else {
			// The driver rejects values under the board minimum (usually 30 %).
			r, _, _ = nvmlSetFan.Call(handle, uintptr(f), uintptr(min(max(pct, 30), 100)))
		}
		if r != 0 {
			return fmt.Errorf("nvml set fan %d: error %d", f, r)
		}
	}
	return nil
}
