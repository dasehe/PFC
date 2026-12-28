// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import (
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var pathGlob = filepath.Glob

// CPUMeter tells how busy the processor was since the previous call.
type CPUMeter struct {
	mu          sync.Mutex
	busy, total uint64
}

// Percent returns nil on the first call and when it cannot be read.
func (m *CPUMeter) Percent() *int {
	busy, total, ok := cpuTimes()
	if !ok {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.since(busy, total)
}

func (m *CPUMeter) since(busy, total uint64) *int {
	lastBusy, lastTotal := m.busy, m.total
	m.busy, m.total = busy, total
	if lastTotal == 0 || total <= lastTotal || busy < lastBusy {
		return nil
	}
	v := int((100*(busy-lastBusy) + (total-lastTotal)/2) / (total - lastTotal))
	v = min(max(v, 0), 100)
	return &v
}

// smiLoad reads the "utilization.gpu, power.draw" columns of nvidia-smi.
func smiLoad(parts []string) (load *int, watts float64) {
	if len(parts) > 0 {
		if v, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil && v >= 0 && v <= 100 {
			load = &v
		}
	}
	if len(parts) > 1 {
		if v, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil && v > 0 {
			watts = v
		}
	}
	return load, watts
}
