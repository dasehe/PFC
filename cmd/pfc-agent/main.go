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
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dasehe/pfc/internal/telemetry"
	"github.com/dasehe/pfc/internal/tlsutil"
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
	detect := flag.Bool("detect", false, "Print the sensors and GPU fan control found on this guest and exit")
	release := flag.Bool("release", false, "Return GPU fans to driver control and exit")
	testFan := flag.String("test-fan", "", "Set every GPU fan to this percentage (or \"auto\"), report the result and exit")
	flag.Parse()

	gpuState := filepath.Join(filepath.Dir(*cfgPath), "gpufans.manual")
	if *detect {
		sensors, gpus := telemetry.CollectAll()
		fmt.Printf("%d temperature sensor(s)\n", len(sensors))
		for _, line := range telemetry.Capabilities(gpus) {
			fmt.Println(line)
		}
		return
	}
	if *testFan != "" {
		_, gpus := telemetry.CollectAll()
		mode, pct := "auto", 0
		if n, err := strconv.Atoi(*testFan); err == nil {
			mode, pct = "manual", min(max(n, 0), 100)
		}
		for _, g := range gpus {
			fmt.Printf("%s %s -> %s: %v\n", g.ID, g.Name, *testFan, telemetry.ApplyGPUFan(g.ID, mode, pct))
		}
		return
	}
	if *release {
		g := &telemetry.GPUFans{Apply: telemetry.ApplyGPUFan, StatePath: gpuState}
		if err := g.Recover(); err != nil {
			log.Fatalf("release GPU fans: %v", err)
		}
		return
	}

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

	gpuFans := &telemetry.GPUFans{
		Apply:  telemetry.ApplyGPUFan,
		Expiry: time.Duration(max(cfg.TTLSeconds, 3*cfg.IntervalS)) * time.Second,

		StatePath: gpuState,
	}
	if !*once {
		if err := gpuFans.Recover(); err != nil {
			log.Printf("could not release GPU fans from a previous run: %v", err)
		}
	}

	client := &http.Client{Timeout: 4 * time.Second}
	if cfg.Fingerprint != "" {
		client.Transport = &http.Transport{TLSClientConfig: tlsutil.PinnedConfig(cfg.Fingerprint)}
	}
	var lastGPUs []telemetry.GPUInfo
	var cpu telemetry.CPUMeter
	send := func() (*updater.ReleaseInfo, map[string]telemetry.GPUDirective, error) {
		if !cfg.Enabled {
			return nil, nil, nil
		}
		sensors, gpus := telemetry.CollectAll()
		lastGPUs = gpus
		cpuPct := cpu.Percent()
		payload := map[string]any{
			"vm_name":     cfg.VMName,
			"os":          runtime.GOOS,
			"arch":        runtime.GOARCH,
			"version":     Version,
			"ttl_seconds": cfg.TTLSeconds,
			"sensors":     sensors,
			"gpus":        gpus,
			"cpu_pct":     cpuPct,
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
			Update     *updater.ReleaseInfo              `json:"update"`
			GPUTargets map[string]telemetry.GPUDirective `json:"gpu_targets"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&ack); err != nil {
			return nil, nil, fmt.Errorf("bad reply: %w", err)
		}
		return ack.Update, ack.GPUTargets, nil
	}

	if *once {
		if _, _, err := send(); err != nil {
			log.Fatalf("send telemetry: %v", err)
		}
		log.Println("telemetry sent successfully")
		return
	}

	// The Windows agent has no console: keep a small log next to its config.
	if runtime.GOOS == "windows" {
		logPath := filepath.Join(filepath.Dir(*cfgPath), "agent.log")
		if st, err := os.Stat(logPath); err == nil && st.Size() > 1<<20 {
			_ = os.Rename(logPath, logPath+".old")
		}
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			defer f.Close()
			log.SetOutput(f)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("pfc-agent %s started (vm=%s, os=%s/%s, server=%s, enabled=%v)", Version, cfg.VMName, runtime.GOOS, runtime.GOARCH, cfg.ServerURL, cfg.Enabled)

	handleTick := func() {
		upd, gpuTargets, err := send()
		if err != nil {
			log.Printf("telemetry error: %v", err)
			if err := gpuFans.Lost(time.Now()); err != nil {
				log.Printf("gpu fan release error: %v", err)
			}
			return
		}
		if err := gpuFans.Sync(telemetry.Guard(gpuTargets, lastGPUs), time.Now()); err != nil {
			log.Printf("gpu fan error: %v", err)
		}
		if upd != nil && upd.TagName != "" && upd.TagName != Version {
			log.Printf("applying agent update %s -> %s...", Version, upd.TagName)
			if err := updater.Apply(upd); err != nil {
				log.Printf("agent update failed: %v", err)
				return
			}
			log.Printf("agent updated to %s, restarting...", upd.TagName)
			_ = gpuFans.ReleaseAll()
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
			if err := gpuFans.ReleaseAll(); err != nil {
				log.Printf("gpu fan release error: %v", err)
			}
			return
		case <-ticker.C:
			handleTick()
		}
	}
}
