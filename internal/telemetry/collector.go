// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// SensorReading represents a single guest temperature reading.
type SensorReading struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	TempC float64 `json:"temp_c"`
}

// GPUInfo describes an individually identified GPU (host or VM passthrough).
type GPUInfo struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Vendor       string  `json:"vendor"`
	TempEdgeC    float64 `json:"temp_edge_c"`
	TempHotspotC float64 `json:"temp_hotspot_c,omitempty"`
	FanRPM       int     `json:"fan_rpm"`
	FanPct       int     `json:"fan_pct"`
	// FanControl is false when this guest cannot drive the fan; Note says why.
	// Agents older than v0.14 send neither.
	FanControl *bool  `json:"fan_control,omitempty"`
	Note       string `json:"note,omitempty"`
	// LoadPct is how busy the card is (nil: unknown) and PowerW what it draws.
	LoadPct *int    `json:"load_pct,omitempty"`
	PowerW  float64 `json:"power_w,omitempty"`
}

// AgentConfig holds local VM agent settings.
type AgentConfig struct {
	ServerURL  string `json:"server_url"`
	AuthToken  string `json:"auth_token"`
	VMName     string `json:"vm_name"`
	IntervalS  int    `json:"interval_s"`
	TTLSeconds int    `json:"ttl_seconds"`
	Enabled    bool   `json:"enabled"`
	// Fingerprint pins the server's self-signed HTTPS certificate.
	Fingerprint string `json:"server_fingerprint,omitempty"`
}

func LoadConfig(path string) (*AgentConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var cfg AgentConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.IntervalS <= 0 {
		cfg.IntervalS = 3
	}
	if cfg.TTLSeconds <= 0 {
		cfg.TTLSeconds = 10
	}
	return &cfg, nil
}

func SaveConfig(path string, cfg *AgentConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func (g *GPUInfo) setControl(ok bool, note string) {
	g.FanControl, g.Note = &ok, note
}

// Capabilities describes, in plain words, what fan control this guest offers.
func Capabilities(gpus []GPUInfo) []string {
	var out []string
	for _, g := range gpus {
		state := "temperature and fan control"
		if g.FanControl != nil && !*g.FanControl {
			state = "temperature only"
		}
		if g.Note != "" {
			state += " (" + g.Note + ")"
		}
		out = append(out, g.ID+" "+g.Name+": "+state)
	}
	return out
}
