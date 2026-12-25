// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package autosetup

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dasehe/pfc/internal/hwmon"
)

// DriverAction describes a safe, whitelisted driver/package check or install action.
type DriverAction struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
}

// DiagnosisReport summarizes motherboard, kernel, sensors, PWM availability, and missing drivers.
type DiagnosisReport struct {
	OS          string         `json:"os"`
	BoardVendor string         `json:"board_vendor"`
	BoardName   string         `json:"board_name"`
	Kernel      string         `json:"kernel"`
	TempCount   int            `json:"temp_count"`
	PWMCount    int            `json:"pwm_count"`
	Actions     []DriverAction `json:"actions"`
	Summary     string         `json:"summary"`
}

// AllowedActionIDs defines the strict whitelist of install/probe actions.
var AllowedActionIDs = map[string]bool{
	"modprobe_nct6775":   true,
	"modprobe_dell_smm":  true,
	"modprobe_it87":      true,
	"install_lm_sensors": true,
	"install_it87_dkms":  true,
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Diagnose inspects the current host hardware and returns recommended driver actions if needed.
func Diagnose(hw *hwmon.Manager) DiagnosisReport {
	vendor := readTrim("/sys/class/dmi/id/board_vendor")
	board := readTrim("/sys/class/dmi/id/board_name")
	kernel := ""
	if out, err := exec.Command("uname", "-r").Output(); err == nil {
		kernel = strings.TrimSpace(string(out))
	}

	tempCount, pwmCount := 0, 0
	if hw != nil {
		if snap, err := hw.Discover(); err == nil {
			tempCount = len(snap.Temps)
			for _, f := range snap.Fans {
				if f.PWMChannel > 0 {
					pwmCount++
				}
			}
		}
	}

	rep := BuildDiagnosis(runtime.GOOS, vendor, board, kernel, tempCount, pwmCount, hasCommand("sensors-detect"))
	if c := Conflicts(); len(c) > 0 {
		rep.Summary = fmt.Sprintf("WARNING: %s is also controlling fans, disable it (systemctl disable --now %s). %s",
			strings.Join(c, ", "), strings.Join(c, " "), rep.Summary)
	}
	return rep
}

// Conflicts lists other fan control services running on this host. PFC is
// self-contained, and two controllers writing the same PWM fight each other.
func Conflicts() []string {
	var found []string
	for _, unit := range []string{"coolercontrold", "fancontrol", "fan2go", "thinkfan"} {
		if exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil {
			found = append(found, unit)
		}
	}
	return found
}

// BuildDiagnosis builds a DiagnosisReport from observed facts (easy to unit test).
func BuildDiagnosis(goos, vendor, board, kernel string, tempCount, pwmCount int, hasSensorsDetect bool) DiagnosisReport {
	rep := DiagnosisReport{
		OS:          goos,
		BoardVendor: vendor,
		BoardName:   board,
		Kernel:      kernel,
		TempCount:   tempCount,
		PWMCount:    pwmCount,
		Actions:     []DriverAction{},
	}

	if goos != "linux" {
		rep.Summary = "Driver checks are only applicable on Linux / Proxmox hosts."
		return rep
	}

	lv := strings.ToLower(vendor + " " + board)
	if pwmCount > 0 {
		rep.Summary = fmt.Sprintf("Ready: %d PWM channel(s) and %d temperature sensor(s) detected.", pwmCount, tempCount)
		if !hasSensorsDetect {
			rep.Actions = append(rep.Actions, DriverAction{
				ID:          "install_lm_sensors",
				Title:       "Install lm-sensors (optional)",
				Description: "Adds sensors / sensors-detect CLI utilities for diagnostics.",
				Recommended: false,
			})
		}
		return rep
	}

	// No PWM channels detected — recommend board-appropriate kernel drivers.
	switch {
	case strings.Contains(lv, "gigabyte"):
		rep.Summary = fmt.Sprintf("No PWM channels found on %s %s. Gigabyte boards typically need it87-dkms (IT8688E).", vendor, board)
		rep.Actions = append(rep.Actions,
			DriverAction{
				ID:          "modprobe_it87",
				Title:       "Load it87 module",
				Description: "Tries loading the stock kernel it87 Super I/O driver.",
				Recommended: false,
			},
			DriverAction{
				ID:          "install_it87_dkms",
				Title:       "Install it87-dkms",
				Description: "Installs kernel headers, DKMS, and compiles the maintained it87 driver for Gigabyte ITE chips.",
				Recommended: true,
			},
		)
	case strings.Contains(lv, "asus"), strings.Contains(lv, "asrock"), strings.Contains(lv, "micro-star"), strings.Contains(lv, "msi"):
		rep.Summary = fmt.Sprintf("No PWM channels found on %s %s. Try loading nct6775 (Nuvoton Super I/O).", vendor, board)
		rep.Actions = append(rep.Actions,
			DriverAction{
				ID:          "modprobe_nct6775",
				Title:       "Load nct6775 module",
				Description: "Loads the Nuvoton Super I/O hwmon driver and persists it across reboots.",
				Recommended: true,
			},
			DriverAction{
				ID:          "install_it87_dkms",
				Title:       "Install it87-dkms (fallback)",
				Description: "Installs the maintained it87 driver if your board uses an ITE Super I/O chip.",
				Recommended: false,
			},
		)
	case strings.Contains(lv, "dell"):
		rep.Summary = fmt.Sprintf("No PWM channels found on %s %s. Try loading dell_smm_hwmon.", vendor, board)
		rep.Actions = append(rep.Actions, DriverAction{
			ID:          "modprobe_dell_smm",
			Title:       "Load dell_smm_hwmon module",
			Description: "Loads the Dell SMM fan driver and persists it across reboots.",
			Recommended: true,
		})
	default:
		rep.Summary = "No PWM channels detected. Try loading standard Super I/O drivers (nct6775 / it87)."
		rep.Actions = append(rep.Actions,
			DriverAction{
				ID:          "modprobe_nct6775",
				Title:       "Load nct6775 module",
				Description: "Loads Nuvoton Super I/O hwmon driver.",
				Recommended: true,
			},
			DriverAction{
				ID:          "install_it87_dkms",
				Title:       "Install it87-dkms",
				Description: "Compiles and installs maintained ITE it87 Super I/O driver via DKMS.",
				Recommended: false,
			},
		)
	}

	if !hasSensorsDetect {
		rep.Actions = append(rep.Actions, DriverAction{
			ID:          "install_lm_sensors",
			Title:       "Install lm-sensors",
			Description: "Installs sensors and sensors-detect for deeper hardware discovery.",
			Recommended: false,
		})
	}
	return rep
}

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// RunAction executes a single whitelisted driver/package action and returns its combined log output.
func RunAction(ctx context.Context, actionID string) (string, error) {
	if !AllowedActionIDs[actionID] {
		return "", fmt.Errorf("unsupported action %q", actionID)
	}
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("driver installation is only supported on Linux")
	}

	var script string
	switch actionID {
	case "modprobe_nct6775":
		script = `set -e; modprobe nct6775; echo nct6775 > /etc/modules-load.d/pfc-nct6775.conf; echo "nct6775 loaded and persisted."`
	case "modprobe_dell_smm":
		script = `set -e; modprobe dell_smm_hwmon; echo dell_smm_hwmon > /etc/modules-load.d/pfc-dell-smm.conf; echo "dell_smm_hwmon loaded and persisted."`
	case "modprobe_it87":
		script = `set -e; modprobe it87 || modprobe it87 ignore_resource_conflict=1; echo it87 > /etc/modules-load.d/pfc-it87.conf; echo "it87 loaded and persisted."`
	case "install_lm_sensors":
		script = `set -e; DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq lm-sensors && echo "lm-sensors installed."`
	case "install_it87_dkms":
		script = `set -e
KVER="$(uname -r)"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
if apt-cache show "proxmox-headers-${KVER}" >/dev/null 2>&1; then
  HDR="proxmox-headers-${KVER}"
elif apt-cache show "pve-headers-${KVER}" >/dev/null 2>&1; then
  HDR="pve-headers-${KVER}"
elif apt-cache show "linux-headers-${KVER}" >/dev/null 2>&1; then
  HDR="linux-headers-${KVER}"
else
  HDR="pve-headers"
fi
apt-get install -y -qq dkms git build-essential "${HDR}"
SRC="$(mktemp -d)"
trap 'rm -rf "$SRC"' EXIT
git clone --depth 1 https://github.com/frankcrawford/it87.git "$SRC"
make -C "$SRC" dkms
if ! modprobe it87; then
  echo "options it87 ignore_resource_conflict=1" > /etc/modprobe.d/pfc-it87.conf
  modprobe it87
fi
echo it87 > /etc/modules-load.d/pfc-it87.conf
echo "it87-dkms installed and loaded."`
	}

	c, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(c, "bash", "-c", script)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}
