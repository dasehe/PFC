// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// RDNA3 and later reject pwm1 writes; amdgpu exposes a five point fan curve
// instead (gpu_od/fan_ctrl/fan_curve, needs the overdrive feature bit).

var amdSpeedRange = regexp.MustCompile(`FAN_CURVE\(fan speed\):\s*(\d+)%\s+(\d+)%`)

// applyAMDCurve sets a flat curve at pct that still reaches full speed when the
// card is hot, or resets to the driver's own behaviour.
func applyAMDCurve(path, mode string, pct int) error {
	// Kernel 6.13+ can also keep the fan spinning below the card's stop temperature.
	zeroRPM := filepath.Join(filepath.Dir(path), "fan_zero_rpm_enable")
	if _, err := os.Stat(zeroRPM); err == nil {
		first := "0"
		if mode == "auto" {
			first = "r"
		}
		for _, line := range []string{first, "c"} {
			if err := os.WriteFile(zeroRPM, []byte(line+"\n"), 0o644); err != nil {
				return fmt.Errorf("zero rpm %q: %w", line, err)
			}
		}
	}
	write := func(line string) error {
		if err := os.WriteFile(path, []byte(line+"\n"), 0o644); err != nil {
			return fmt.Errorf("fan curve %q: %w", line, err)
		}
		return nil
	}
	if mode == "auto" {
		if err := write("r"); err != nil {
			return err
		}
		return write("c") // the reset is only staged until committed
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	low, high := 20, 100
	if m := amdSpeedRange.FindStringSubmatch(string(data)); m != nil {
		low, _ = strconv.Atoi(m[1])
		high, _ = strconv.Atoi(m[2])
	}
	pct = min(max(pct, low), high)
	for i, temp := range []int{25, 40, 55, 75, 90} {
		speed := pct
		if i == 4 {
			speed = high
		}
		if err := write(strings.Join([]string{strconv.Itoa(i), strconv.Itoa(temp), strconv.Itoa(speed)}, " ")); err != nil {
			return err
		}
	}
	return write("c")
}
