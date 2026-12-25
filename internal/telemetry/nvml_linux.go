// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build linux

package telemetry

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// The agent is a static binary and cannot load libnvidia-ml itself; a few lines
// of Python (present wherever the driver is) reach the same NVML calls.
const nvmlScript = `
import ctypes, sys
lib = ctypes.CDLL("libnvidia-ml.so.1")
def ok(code):
    if code != 0:
        sys.exit("NVML error %d" % code)
ok(lib.nvmlInit_v2())
dev, fans = ctypes.c_void_p(), ctypes.c_uint()
ok(lib.nvmlDeviceGetHandleByIndex_v2(int(sys.argv[1]), ctypes.byref(dev)))
ok(lib.nvmlDeviceGetNumFans(dev, ctypes.byref(fans)))
if sys.argv[2] == "probe":
    print(fans.value)
for f in range(fans.value if sys.argv[2] != "probe" else 0):
    if sys.argv[2] == "auto":
        ok(lib.nvmlDeviceSetDefaultFanSpeed_v2(dev, f))
    else:
        ok(lib.nvmlDeviceSetFanSpeed_v2(dev, f, max(30, min(100, int(sys.argv[2])))))
`

func nvml(index int, action string) (string, error) {
	out, err := exec.Command("python3", "-I", "-c", nvmlScript, strconv.Itoa(index), action).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		lines := strings.Split(text, "\n")
		return "", fmt.Errorf("%s: %w", lines[len(lines)-1], err)
	}
	return text, nil
}
