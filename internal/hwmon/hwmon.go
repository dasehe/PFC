// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package hwmon

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const DefaultBaseDir = "/sys/class/hwmon"

// TempSensor describes a discovered sysfs temperature input.
type TempSensor struct {
	ID         string  `json:"id"`
	Driver     string  `json:"driver"`
	DevicePath string  `json:"device_path"`
	Channel    int     `json:"channel"`
	Label      string  `json:"label"`
	TempC      float64 `json:"temp_c"`
}

// FanChannel describes a discovered sysfs fan/PWM channel.
type FanChannel struct {
	ID         string `json:"id"`
	Driver     string `json:"driver"`
	DevicePath string `json:"device_path"`
	HwmonDir   string `json:"hwmon_dir"`
	PWMChannel int    `json:"pwm_channel"`
	FanChannel int    `json:"fan_channel"`
	Label      string `json:"label"`
	RPM        int    `json:"rpm"`
	PWM        int    `json:"pwm"`        // 0-255
	PWMEnable  int    `json:"pwm_enable"` // 1=manual, 2=auto
	Writable   bool   `json:"writable"`
}

// Snapshot holds all discovered sensors and fan channels.
type Snapshot struct {
	Temps []TempSensor `json:"temps"`
	Fans  []FanChannel `json:"fans"`
}

// Manager discovers and controls hwmon devices on Linux.
type Manager struct {
	baseDir string
}

func NewManager(baseDir string) *Manager {
	if baseDir == "" {
		baseDir = DefaultBaseDir
	}
	return &Manager{baseDir: baseDir}
}

// Discover scans baseDir for all temperature sensors and PWM/fan channels.
func (m *Manager) Discover() (*Snapshot, error) {
	entries, err := os.ReadDir(m.baseDir)
	if err != nil {
		return nil, fmt.Errorf("read hwmon dir %s: %w", m.baseDir, err)
	}

	snap := &Snapshot{
		Temps: []TempSensor{},
		Fans:  []FanChannel{},
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "hwmon") {
			continue
		}
		dir := filepath.Join(m.baseDir, entry.Name())
		driver := readTrimmed(filepath.Join(dir, "name"))
		if driver == "" {
			driver = entry.Name()
		}
		devPath := resolveDevicePath(dir, entry.Name())

		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		pwmChannels := map[int]bool{}
		fanChannels := map[int]bool{}
		tempChannels := map[int]bool{}

		for _, f := range files {
			name := f.Name()
			if ch, ok := parseChannel(name, "temp", "_input"); ok {
				tempChannels[ch] = true
			} else if ch, ok := parseChannel(name, "pwm", ""); ok {
				pwmChannels[ch] = true
			} else if ch, ok := parseChannel(name, "fan", "_input"); ok {
				fanChannels[ch] = true
			}
		}

		for ch := range tempChannels {
			raw := readTrimmed(filepath.Join(dir, fmt.Sprintf("temp%d_input", ch)))
			milli, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				continue
			}
			label := readTrimmed(filepath.Join(dir, fmt.Sprintf("temp%d_label", ch)))
			if label == "" {
				label = fmt.Sprintf("%s temp%d", driver, ch)
			}
			snap.Temps = append(snap.Temps, TempSensor{
				ID:         fmt.Sprintf("%s:%s:temp%d", driver, devPath, ch),
				Driver:     driver,
				DevicePath: devPath,
				Channel:    ch,
				Label:      label,
				TempC:      milli / 1000.0,
			})
		}

		// Pair PWM channels with matching fanN_input if present.
		seenFans := map[int]bool{}
		for ch := range pwmChannels {
			seenFans[ch] = true
			snap.Fans = append(snap.Fans, buildFanChannel(dir, driver, devPath, ch, ch, fanChannels[ch]))
		}
		for ch := range fanChannels {
			if seenFans[ch] {
				continue
			}
			snap.Fans = append(snap.Fans, buildFanChannel(dir, driver, devPath, 0, ch, true))
		}
	}

	sort.Slice(snap.Temps, func(i, j int) bool { return snap.Temps[i].ID < snap.Temps[j].ID })
	sort.Slice(snap.Fans, func(i, j int) bool { return snap.Fans[i].ID < snap.Fans[j].ID })
	return snap, nil
}

// SetPWMPercent sets a PWM channel to manual mode (pwm_enable=1) and writes 0..100%.
func (m *Manager) SetPWMPercent(driver, devPath string, pwmChannel, percent int) error {
	if pwmChannel <= 0 {
		return fmt.Errorf("invalid pwm channel %d", pwmChannel)
	}
	dir, err := m.findHwmonDir(driver, devPath)
	if err != nil {
		return err
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	rawPWM := (percent * 255) / 100

	enableFile := filepath.Join(dir, fmt.Sprintf("pwm%d_enable", pwmChannel))
	if _, err := os.Stat(enableFile); err == nil {
		if readTrimmed(enableFile) != "1" {
			if err := os.WriteFile(enableFile, []byte("1"), 0o644); err != nil {
				return fmt.Errorf("enable manual pwm%d: %w", pwmChannel, err)
			}
		}
	}

	pwmFile := filepath.Join(dir, fmt.Sprintf("pwm%d", pwmChannel))
	if err := os.WriteFile(pwmFile, []byte(strconv.Itoa(rawPWM)), 0o644); err != nil {
		return fmt.Errorf("write pwm%d=%d: %w", pwmChannel, rawPWM, err)
	}
	return nil
}

// RestoreBIOS sets pwmN_enable back to 2 (automatic BIOS control).
func (m *Manager) RestoreBIOS(driver, devPath string, pwmChannel int) error {
	if pwmChannel <= 0 {
		return nil
	}
	dir, err := m.findHwmonDir(driver, devPath)
	if err != nil {
		return err
	}
	enableFile := filepath.Join(dir, fmt.Sprintf("pwm%d_enable", pwmChannel))
	if _, err := os.Stat(enableFile); err != nil {
		return nil
	}
	return os.WriteFile(enableFile, []byte("2"), 0o644)
}

func (m *Manager) findHwmonDir(driver, devPath string) (string, error) {
	entries, err := os.ReadDir(m.baseDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "hwmon") {
			continue
		}
		dir := filepath.Join(m.baseDir, entry.Name())
		d := readTrimmed(filepath.Join(dir, "name"))
		if d == "" {
			d = entry.Name()
		}
		if d == driver && resolveDevicePath(dir, entry.Name()) == devPath {
			return dir, nil
		}
	}
	return "", fmt.Errorf("hwmon device not found: driver=%s path=%s", driver, devPath)
}

func buildFanChannel(dir, driver, devPath string, pwmCh, fanCh int, hasFan bool) FanChannel {
	fc := FanChannel{
		ID:         fmt.Sprintf("%s:%s:pwm%d:fan%d", driver, devPath, pwmCh, fanCh),
		Driver:     driver,
		DevicePath: devPath,
		HwmonDir:   dir,
		PWMChannel: pwmCh,
		FanChannel: fanCh,
		Label:      fmt.Sprintf("%s fan%d", driver, fanCh),
	}
	if hasFan {
		if lbl := readTrimmed(filepath.Join(dir, fmt.Sprintf("fan%d_label", fanCh))); lbl != "" {
			fc.Label = lbl
		}
		if v, err := strconv.Atoi(readTrimmed(filepath.Join(dir, fmt.Sprintf("fan%d_input", fanCh)))); err == nil {
			fc.RPM = v
		}
	}
	if pwmCh > 0 {
		pwmFile := filepath.Join(dir, fmt.Sprintf("pwm%d", pwmCh))
		if v, err := strconv.Atoi(readTrimmed(pwmFile)); err == nil {
			fc.PWM = v
		}
		if v, err := strconv.Atoi(readTrimmed(filepath.Join(dir, fmt.Sprintf("pwm%d_enable", pwmCh)))); err == nil {
			fc.PWMEnable = v
		}
		if info, err := os.Stat(pwmFile); err == nil {
			fc.Writable = info.Mode()&0o200 != 0
		}
	}
	return fc
}

func resolveDevicePath(dir, fallback string) string {
	target, err := filepath.EvalSymlinks(filepath.Join(dir, "device"))
	if err != nil {
		return fallback
	}
	return target
}

func parseChannel(name, prefix, suffix string) (int, bool) {
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return 0, false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
	if mid == "" {
		return 0, false
	}
	ch, err := strconv.Atoi(mid)
	if err != nil || ch <= 0 {
		return 0, false
	}
	return ch, true
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
