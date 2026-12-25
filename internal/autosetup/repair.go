// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package autosetup

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/hwmon"
)

// usesIt87Build reports whether PFC (or DKMS) built the out-of-tree it87 driver.
func usesIt87Build(ctx context.Context) bool {
	if loadProvisioned().DKMSIt87 {
		return true
	}
	out, err := shell(ctx, "command -v dkms >/dev/null && dkms status 2>/dev/null")
	return err == nil && strings.Contains(out, "it87")
}

// Repair runs before the server starts. It loads the drivers chosen at install
// time (so it works whatever the init system does at boot) and, after a kernel
// change, rebuilds the out-of-tree driver that would otherwise be missing.
func Repair(ctx context.Context, hw *hwmon.Manager, log func(string)) error {
	if os.Geteuid() != 0 {
		return nil
	}
	for _, m := range loadProvisioned().Modules {
		_, _ = shell(ctx, "modprobe "+m)
	}
	if !usesIt87Build(ctx) {
		return nil
	}
	if _, err := shell(ctx, it87ReadyScript); err == nil {
		_, _ = shell(ctx, "modprobe it87")
		time.Sleep(time.Second)
		return nil
	}
	log("it87 is not available for this kernel: rebuilding it")
	if out, err := shell(ctx, distroScript+it87BuildScript); err != nil {
		log("it87 rebuild failed, the fans stay with the BIOS: " + lastLine(out))
		return err
	}
	time.Sleep(time.Second)
	log("it87 rebuilt")
	return nil
}
