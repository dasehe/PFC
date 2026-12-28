// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"syscall"
	"unsafe"
)

var getSystemTimes = syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemTimes")

// cpuTimes returns the busy and total processor time since boot.
func cpuTimes() (busy, total uint64, ok bool) {
	var idle, kernel, user syscall.Filetime
	if r, _, _ := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); r == 0 {
		return 0, 0, false
	}
	ticks := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	total = ticks(kernel) + ticks(user) // kernel time includes idle
	return total - ticks(idle), total, true
}
