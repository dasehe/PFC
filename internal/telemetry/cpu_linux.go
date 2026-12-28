// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build !windows

package telemetry

import (
	"os"
	"strconv"
	"strings"
)

// cpuTimes returns the busy and total processor time since boot.
func cpuTimes() (busy, total uint64, ok bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 6 || fields[0] != "cpu" {
		return 0, 0, false
	}
	for i, f := range fields[1:min(len(fields), 9)] { // guest time is inside user
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += v
		if i != 3 && i != 4 { // idle and waiting for disks
			busy += v
		}
	}
	return busy, total, true
}

// amdLoad reads how busy an amdgpu card is and what it draws.
func amdLoad(card string) (load *int, watts float64) {
	if data, err := os.ReadFile(card + "/gpu_busy_percent"); err == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			load = &v
		}
	}
	for _, name := range []string{"power1_average", "power1_input"} {
		if m, _ := pathGlob(card + "/hwmon/hwmon*/" + name); len(m) > 0 {
			if data, err := os.ReadFile(m[0]); err == nil {
				if v, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64); err == nil {
					return load, v / 1e6
				}
			}
		}
	}
	return load, 0
}
