// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package hwmon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// original is what a PWM channel looked like before PFC first wrote to it.
type original struct {
	Driver     string `json:"driver"`
	DevicePath string `json:"device_path"`
	Channel    int    `json:"channel"`
	HasEnable  bool   `json:"has_enable"`
	Enable     int    `json:"enable"`
	PWM        int    `json:"pwm"` // raw 0..255, -1 if unreadable
	// Active means PFC has written since the last restore. The entry itself is
	// kept until reboot, so a later takeover can never mistake our own manual
	// mode for what the BIOS had.
	Active bool `json:"active"`
}

func channelKey(driver, devPath string, ch int) string {
	return fmt.Sprintf("%s|%s|%d", driver, devPath, ch)
}

// SetStatePath makes the original channel modes survive a crash or restart of
// the process. The file belongs on a tmpfs such as /run: a reboot resets the
// hardware, so the saved modes must not outlive it.
func (m *Manager) SetStatePath(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statePath = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved []original
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	for _, o := range saved {
		m.originals[channelKey(o.Driver, o.DevicePath, o.Channel)] = o
	}
	return nil
}

func (m *Manager) persistLocked() {
	if m.statePath == "" {
		return
	}
	list := make([]original, 0, len(m.originals))
	for _, o := range m.originals {
		list = append(list, o)
	}
	data, err := json.Marshal(list)
	if err != nil || os.MkdirAll(filepath.Dir(m.statePath), 0o755) != nil {
		return
	}
	tmp := m.statePath + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, m.statePath)
	}
}

// remember records the channel state before the first write to it.
func (m *Manager) remember(dir, driver, devPath string, ch int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := channelKey(driver, devPath, ch)
	if o, ok := m.originals[key]; ok {
		if !o.Active {
			o.Active = true
			m.originals[key] = o
			m.persistLocked()
		}
		return
	}
	o := original{Driver: driver, DevicePath: devPath, Channel: ch, PWM: -1, Active: true}
	enableFile := filepath.Join(dir, fmt.Sprintf("pwm%d_enable", ch))
	if _, err := os.Stat(enableFile); err == nil {
		o.HasEnable = true
		o.Enable = 2 // write-only on some drivers (dell_smm): assume automatic
		if v, err := strconv.Atoi(readTrimmed(enableFile)); err == nil {
			o.Enable = v
		}
	}
	if v, err := strconv.Atoi(readTrimmed(filepath.Join(dir, fmt.Sprintf("pwm%d", ch)))); err == nil {
		o.PWM = v
	}
	m.originals[key] = o
	m.persistLocked()
}

// HandsOffIsAutomatic reports whether releasing the channel leaves the hardware
// regulating the fan by itself. When false, releasing would freeze the fan at a
// fixed duty, so callers that lost their temperature source must not rely on it.
func (m *Manager) HandsOffIsAutomatic(driver, devPath string, ch int) bool {
	m.mu.Lock()
	o, ok := m.originals[channelKey(driver, devPath, ch)]
	m.mu.Unlock()
	if ok {
		return o.HasEnable && o.Enable != 1
	}
	dir, err := m.findHwmonDir(driver, devPath)
	if err != nil {
		return false
	}
	v := readTrimmed(filepath.Join(dir, fmt.Sprintf("pwm%d_enable", ch)))
	return v != "" && v != "1"
}

// RestoreBIOS gives a channel back in the mode it had before PFC took it over.
// Channels PFC has not written to since the last restore are left untouched.
func (m *Manager) RestoreBIOS(driver, devPath string, pwmChannel int) error {
	return m.restore(driver, devPath, pwmChannel, false)
}

// restore with force also rewrites channels believed to be released already:
// after a crash or a second process the belief may be stale.
func (m *Manager) restore(driver, devPath string, pwmChannel int, force bool) error {
	if pwmChannel <= 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := channelKey(driver, devPath, pwmChannel)
	o, ok := m.originals[key]
	if !ok || (!o.Active && !force) {
		return nil
	}
	dir, err := m.findHwmonDir(driver, devPath)
	if err != nil {
		return err
	}
	pwmFile := filepath.Join(dir, fmt.Sprintf("pwm%d", pwmChannel))
	enableFile := filepath.Join(dir, fmt.Sprintf("pwm%d_enable", pwmChannel))
	// A fixed duty only matters when the original mode was manual or there is no mode at all.
	if (!o.HasEnable || o.Enable == 1) && o.PWM >= 0 {
		if err := os.WriteFile(pwmFile, []byte(strconv.Itoa(o.PWM)), 0o644); err != nil {
			return err
		}
	}
	if o.HasEnable {
		if err := os.WriteFile(enableFile, []byte(strconv.Itoa(o.Enable)), 0o644); err != nil {
			if err2 := os.WriteFile(enableFile, []byte("2"), 0o644); err2 != nil {
				return err
			}
		}
	}
	o.Active = false
	m.originals[key] = o
	m.persistLocked()
	return nil
}

// RestoreAll releases every channel PFC has ever taken over since boot.
func (m *Manager) RestoreAll() error {
	m.mu.Lock()
	list := make([]original, 0, len(m.originals))
	for _, o := range m.originals {
		list = append(list, o)
	}
	m.mu.Unlock()
	var errs []error
	for _, o := range list {
		errs = append(errs, m.restore(o.Driver, o.DevicePath, o.Channel, true))
	}
	return errors.Join(errs...)
}

// OriginalDuty is the percentage the channel ran at before PFC touched it.
func (m *Manager) OriginalDuty(driver, devPath string, ch int) (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.originals[channelKey(driver, devPath, ch)]
	if !ok || o.PWM < 0 {
		return 0, false
	}
	return o.PWM * 100 / 255, true
}
