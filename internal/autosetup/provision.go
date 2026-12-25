// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package autosetup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/hwmon"
)

// ProvisionState records what PFC added to the host, so it can be undone.
type ProvisionState struct {
	Modules  []string `json:"modules,omitempty"` // persisted in modules-load.d
	DKMSIt87 bool     `json:"dkms_it87,omitempty"`
}

const provisionFile = "/etc/pfc/provisioned.json"

func loadProvisioned() ProvisionState {
	var st ProvisionState
	if b, err := os.ReadFile(provisionFile); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func saveProvisioned(st ProvisionState) {
	if b, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(provisionFile), 0o750)
		_ = os.WriteFile(provisionFile, b, 0o600)
	}
}

func shell(ctx context.Context, script string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(c, "bash", "-c", script).CombinedOutput()
	return string(out), err
}

func pwmCount(hw *hwmon.Manager) int {
	n := 0
	if snap, err := hw.Discover(); err == nil {
		for _, f := range snap.Fans {
			if f.PWMChannel > 0 {
				n++
			}
		}
	}
	return n
}

// motherboardPWM counts controllable channels that are not a graphics card's.
func motherboardPWM(hw *hwmon.Manager) int {
	n := 0
	if snap, err := hw.Discover(); err == nil {
		for _, f := range snap.Fans {
			if f.PWMChannel > 0 && f.Driver != "nouveau" && f.Driver != "amdgpu" {
				n++
			}
		}
	}
	return n
}

// Candidates lists the Super I/O modules worth trying on a board, best first.
func Candidates(vendor string) []string {
	v := strings.ToLower(vendor)
	switch {
	case strings.Contains(v, "gigabyte"):
		return []string{"it87", "nct6775"}
	case strings.Contains(v, "dell"):
		return []string{"dell_smm_hwmon"}
	default:
		return []string{"nct6775", "it87", "nct6683", "f71882fg", "w83627ehf"}
	}
}

// Provision installs whatever this machine needs to read its sensors and drive
// its fans. It changes nothing that already works.
func Provision(ctx context.Context, hw *hwmon.Manager, log func(string)) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("provisioning needs root")
	}
	st := loadProvisioned()
	defer func() { saveProvisioned(st) }()

	for _, unit := range Conflicts() {
		log("Disabling " + unit + ": two programs cannot control the same fans")
		_, _ = shell(ctx, "systemctl disable --now "+unit+" 2>/dev/null || { rc-service "+unit+" stop; rc-update del "+unit+"; }")
	}
	if !hasCommand("sensors") {
		log("Installing lm-sensors")
		if out, err := RunAction(ctx, "install_lm_sensors"); err != nil {
			log("lm-sensors not installed: " + lastLine(out))
		}
	}
	load := func(module string) bool {
		before := motherboardPWM(hw)
		if _, err := shell(ctx, "modprobe "+module); err != nil {
			return false
		}
		time.Sleep(time.Second)
		return motherboardPWM(hw) > before
	}
	persist := func(module string) {
		_ = os.MkdirAll("/etc/modules-load.d", 0o755)
		if os.WriteFile("/etc/modules-load.d/pfc-"+module+".conf", []byte(module+"\n"), 0o644) == nil {
			st.Modules = append(st.Modules, module)
		}
	}
	// Disk temperatures for SATA drives; harmless where there are none.
	if _, err := os.Stat("/sys/module/drivetemp"); err != nil {
		if _, err := shell(ctx, "modprobe drivetemp"); err == nil {
			persist("drivetemp")
		}
	}
	// A driver built earlier may only be missing for this kernel.
	if motherboardPWM(hw) == 0 {
		if err := Repair(ctx, hw, log); err != nil {
			log("repair: " + err.Error())
		}
	}
	vendor := readTrim("/sys/class/dmi/id/board_vendor")
	if motherboardPWM(hw) == 0 {
		for _, m := range Candidates(vendor) {
			log("Trying kernel driver " + m)
			if load(m) {
				persist(m)
				log("Driver " + m + " found the fan controller")
				break
			}
			_, _ = shell(ctx, "modprobe -r "+m)
		}
	}
	if motherboardPWM(hw) == 0 && !strings.Contains(strings.ToLower(vendor), "dell") {
		log("Building the maintained it87 driver (ITE chips the kernel does not support)")
		out, err := RunAction(ctx, "install_it87_dkms")
		if err == nil && motherboardPWM(hw) > 0 {
			st.DKMSIt87 = true
			saveProvisioned(st)
			log("it87 driver installed")
		} else {
			log("it87 build did not expose fans: " + lastLine(out))
		}
	}
	if usesIt87Build(ctx) {
		st.DKMSIt87 = true
		log("Keeping kernel headers that follow kernel updates")
		if out, err := shell(ctx, distroScript+"install_headers"); err != nil {
			log("headers: " + lastLine(out))
		}
	}
	log(fmt.Sprintf("%d controllable fan channel(s) available", pwmCount(hw)))
	return nil
}

// Unprovision removes the drivers and settings Provision added.
func Unprovision(ctx context.Context, log func(string)) {
	st := loadProvisioned()
	if st.DKMSIt87 {
		log("Removing it87 DKMS driver")
		_, _ = shell(ctx, `modprobe -r it87; command -v dkms >/dev/null && dkms status 2>/dev/null | grep '^it87' | cut -d, -f1 | sort -u | while read -r m; do dkms remove "$m" --all; rm -rf "/usr/src/${m%/*}-${m#*/}"; done; rm -f /etc/modules-load.d/pfc-it87.conf /etc/modprobe.d/pfc-it87.conf; rm -rf /var/lib/pfc/it87; find /lib/modules -name it87.ko -path "*updates*" -delete 2>/dev/null; depmod`)
	}
	for _, m := range st.Modules {
		log("Removing driver autoload " + m)
		_ = os.Remove("/etc/modules-load.d/pfc-" + m + ".conf")
		_, _ = shell(ctx, "modprobe -r "+m)
	}
	_ = os.Remove(provisionFile)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}
