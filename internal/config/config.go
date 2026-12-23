// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Mode defines how pfc-server controls PWM channels.
type Mode string

const (
	ModeBIOS       Mode = "bios"
	ModeHost       Mode = "host"
	ModeVMAssisted Mode = "vm-assisted"
	ModeManual     Mode = "manual"
)

// Config holds the full persistent configuration for pfc-server.
type Config struct {
	Server        ServerConfig       `json:"server"`
	Mode          Mode               `json:"mode"`
	ActiveProfile string             `json:"active_profile"`
	CriticalTempC float64            `json:"critical_temp_c"`
	PollIntervalS int                `json:"poll_interval_s"`
	Fans          []FanConfig        `json:"fans"`
	VMs           []VMConfig         `json:"vms,omitempty"`
	GPUControls   []GPUControlConfig `json:"gpu_controls,omitempty"`
	Curves        []CurveConfig      `json:"curves"`
	Profiles      []ProfileConfig    `json:"profiles"`
	UIPrefs       UIPrefs            `json:"ui_prefs,omitempty"`
}

// VMConfig persists linked/configured VMs.
type VMConfig struct {
	Name    string `json:"name"`
	OS      string `json:"os"`
	Enabled bool   `json:"enabled"`
}

// UIPrefs stores Web UI section order, visibility, collapsed state, and sensor aliases.
type UIPrefs struct {
	SectionOrder      []string          `json:"section_order,omitempty"`
	HiddenSections    []string          `json:"hidden_sections,omitempty"`
	CollapsedSections []string          `json:"collapsed_sections,omitempty"`
	HiddenSensors     []string          `json:"hidden_sensors,omitempty"`
	SensorAliases     map[string]string `json:"sensor_aliases,omitempty"`
}

// GPUControlConfig defines fan control for a host or VM-passthrough GPU.
type GPUControlConfig struct {
	ID       string `json:"id"`        // e.g. "vm:vDSH:gpu0"
	Name     string `json:"name"`      // friendly display name
	Mode     string `json:"mode"`      // "auto" (Zero-RPM/driver), "fixed", or "curve"
	FixedPWM int    `json:"fixed_pwm"` // 0..100
	CurveID  string `json:"curve_id"`
	MinPWM   int    `json:"min_pwm"`
	MaxPWM   int    `json:"max_pwm"`
}

type ServerConfig struct {
	ListenAddr string `json:"listen_addr"`
	AuthToken  string `json:"auth_token"`
	NoAuth     bool   `json:"no_auth,omitempty"`
}

type FanConfig struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	DevicePath string `json:"device_path"`
	PWMChannel int    `json:"pwm_channel"`
	FanChannel int    `json:"fan_channel"`
	Mode       string `json:"mode,omitempty"` // "curve" (default) or "manual"
	MinPWM     int    `json:"min_pwm"`
	MaxPWM     int    `json:"max_pwm"`
	StartPWM   int    `json:"start_pwm,omitempty"` // kickstart % from 0 RPM
	StopPWM    int    `json:"stop_pwm,omitempty"`  // minimum % to keep spinning
	CurveID    string `json:"curve_id"`
	ManualPWM  int    `json:"manual_pwm"`
	Enabled    bool   `json:"enabled"`
}

type SensorRef struct {
	Source   string  `json:"source"`    // "host" or "vm:<vm_name>"
	SensorID string  `json:"sensor_id"` // e.g. "k10temp:temp1" or "gpu_edge"
	Weight   float64 `json:"weight,omitempty"`
}

type CurvePoint struct {
	TempC float64 `json:"temp_c"`
	PWM   int     `json:"pwm"`
}

type CurveConfig struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	CombineMode   string       `json:"combine_mode"` // "max" or "avg"
	Sources       []SensorRef  `json:"sources"`
	Points        []CurvePoint `json:"points"`
	HysteresisC   float64      `json:"hysteresis_c"`
	RampUpPctPerS float64      `json:"ramp_up_pct_per_s"`
	RampDnPctPerS float64      `json:"ramp_down_pct_per_s"`
}

type ProfileFanSetting struct {
	Mode      string `json:"mode,omitempty"`
	CurveID   string `json:"curve_id,omitempty"`
	ManualPWM int    `json:"manual_pwm,omitempty"`
}

type ProfileConfig struct {
	ID          string                       `json:"id"`
	Name        string                       `json:"name"`
	Mode        Mode                         `json:"mode"`
	FanCurves   map[string]string            `json:"fan_curves,omitempty"` // legacy fan_id -> curve_id
	FanSettings map[string]ProfileFanSetting `json:"fan_settings,omitempty"`
	GPUControls []GPUControlConfig           `json:"gpu_controls,omitempty"`
}

// DefaultConfig returns a safe baseline configuration.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			ListenAddr: "0.0.0.0:9876",
			AuthToken:  generateToken(),
		},
		Mode:          ModeBIOS,
		ActiveProfile: "balanced",
		CriticalTempC: 85.0,
		PollIntervalS: 1,
		Fans:          []FanConfig{},
		Curves: []CurveConfig{
			{
				ID:            "default-quiet",
				Name:          "Quiet Curve",
				CombineMode:   "max",
				Sources:       []SensorRef{},
				HysteresisC:   2.0,
				RampUpPctPerS: 15.0,
				RampDnPctPerS: 5.0,
				Points: []CurvePoint{
					{TempC: 35, PWM: 25},
					{TempC: 55, PWM: 40},
					{TempC: 70, PWM: 65},
					{TempC: 82, PWM: 100},
				},
			},
		},
		Profiles: []ProfileConfig{
			{
				ID:        "balanced",
				Name:      "Balanced (Host)",
				Mode:      ModeHost,
				FanCurves: map[string]string{},
			},
			{
				ID:        "gaming",
				Name:      "Gaming (VM Assisted)",
				Mode:      ModeVMAssisted,
				FanCurves: map[string]string{},
			},
		},
	}
}

// Load reads config from disk, or creates a default config if missing.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := DefaultConfig()
			if saveErr := Save(path, cfg); saveErr != nil {
				return nil, saveErr
			}
			return cfg, nil
		}
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.PollIntervalS <= 0 {
		cfg.PollIntervalS = 1
	}
	if cfg.CriticalTempC <= 0 {
		cfg.CriticalTempC = 85.0
	}
	if !cfg.Server.NoAuth && cfg.Server.AuthToken == "" {
		cfg.Server.AuthToken = generateToken()
	}
	return &cfg, nil
}

// Save writes config atomically to disk.
func Save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func generateToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "pfc-change-me-token"
	}
	return hex.EncodeToString(b)
}
