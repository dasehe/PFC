// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/dasehe/pfc/internal/telemetry"
	"github.com/dasehe/pfc/internal/updater"
)

// Version is injected at build time via -ldflags "-X main.Version=...".
var Version = "v0.0.0-dev"

func defaultConfigPath() string {
	if runtime.GOOS == "windows" {
		return `C:\ProgramData\PFC\agent.json`
	}
	return "/etc/pfc/agent.json"
}

func main() {
	updater.CleanupOld()

	cfgPath := flag.String("config", defaultConfigPath(), "Path to agent JSON configuration")
	serverURL := flag.String("server", "", "Override pfc-server URL")
	token := flag.String("token", "", "Override Bearer auth token")
	vmName := flag.String("vm", "", "Override VM name")
	once := flag.Bool("once", false, "Send one telemetry sample and exit")
	flag.Parse()

	cfg, err := telemetry.LoadConfig(*cfgPath)
	if err != nil {
		if *serverURL == "" {
			log.Fatalf("load config %s: %v", *cfgPath, err)
		}
		host, _ := os.Hostname()
		cfg = &telemetry.AgentConfig{
			ServerURL:  *serverURL,
			AuthToken:  *token,
			VMName:     host,
			IntervalS:  3,
			TTLSeconds: 10,
			Enabled:    true,
		}
	}
	if *serverURL != "" {
		cfg.ServerURL = *serverURL
	}
	if *token != "" {
		cfg.AuthToken = *token
	}
	if *vmName != "" {
		cfg.VMName = *vmName
	}

	type gpuDirective struct {
		Mode string `json:"mode"`
		PWM  int    `json:"pwm"`
	}
	lastGPU := map[string]gpuDirective{}

	client := &http.Client{Timeout: 4 * time.Second}
	send := func() (*updater.ReleaseInfo, map[string]gpuDirective, error) {
		if !cfg.Enabled {
			return nil, nil, nil
		}
		sensors, gpus := telemetry.CollectAll()
		payload := map[string]any{
			"vm_name":         cfg.VMName,
			"os":              runtime.GOOS,
			"arch":            runtime.GOARCH,
			"version":         Version,
			"ttl_seconds":     cfg.TTLSeconds,
			"desired_profile": cfg.DesiredProfile,
			"sensors":         sensors,
			"gpus":            gpus,
		}
		body, _ := json.Marshal(payload)
		url := strings.TrimRight(cfg.ServerURL, "/") + "/api/v1/telemetry"
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return nil, nil, fmt.Errorf("server returned %s", resp.Status)
		}
		var ack struct {
			Update     *updater.ReleaseInfo    `json:"update"`
			GPUTargets map[string]gpuDirective `json:"gpu_targets"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&ack)
		return ack.Update, ack.GPUTargets, nil
	}

	if *once {
		if _, _, err := send(); err != nil {
			log.Fatalf("send telemetry: %v", err)
		}
		log.Println("telemetry sent successfully")
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("pfc-agent %s started (vm=%s, os=%s/%s, server=%s, enabled=%v)", Version, cfg.VMName, runtime.GOOS, runtime.GOARCH, cfg.ServerURL, cfg.Enabled)

	handleTick := func() {
		upd, gpuTargets, err := send()
		if err != nil {
			log.Printf("telemetry error: %v", err)
			return
		}
		for gpuID, dir := range gpuTargets {
			if prev, ok := lastGPU[gpuID]; !ok || prev.Mode != dir.Mode || prev.PWM != dir.PWM {
				if err := telemetry.ApplyGPUFan(gpuID, dir.Mode, dir.PWM); err != nil {
					log.Printf("gpu fan (%s) error: %v", gpuID, err)
				} else {
					lastGPU[gpuID] = dir
				}
			}
		}
		if upd != nil && upd.TagName != "" && upd.TagName != Version {
			log.Printf("applying agent update %s -> %s...", Version, upd.TagName)
			if err := updater.Apply(upd); err != nil {
				log.Printf("agent update failed: %v", err)
				return
			}
			log.Printf("agent updated to %s, restarting...", upd.TagName)
			updater.RestartSelf()
			os.Exit(0)
		}
	}

	handleTick()

	ticker := time.NewTicker(time.Duration(cfg.IntervalS) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("pfc-agent stopping")
			return
		case <-ticker.C:
			handleTick()
		}
	}
}
