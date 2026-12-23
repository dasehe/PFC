// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package updater

import (
	"os/exec"
	"syscall"
)

// RestartSelf triggers a hidden background restart on Windows via Scheduled Task.
func RestartSelf() {
	cmd := exec.Command("cmd", "/c", "ping -n 2 127.0.0.1 >nul & schtasks /run /tn PFC-Agent")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}
