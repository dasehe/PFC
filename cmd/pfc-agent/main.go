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
)

func defaultConfigPath() string {
	if runtime.GOOS == "windows" {
		return `C:\ProgramData\PFC\agent.json`
	}
	return "/etc/pfc/agent.json"
}

func main() {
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

	client := &http.Client{Timeout: 4 * time.Second}
	send := func() error {
		if !cfg.Enabled {
			return nil
		}
		sensors := telemetry.CollectSensors()
		payload := map[string]any{
			"vm_name":         cfg.VMName,
			"os":              runtime.GOOS,
			"ttl_seconds":     cfg.TTLSeconds,
			"desired_profile": cfg.DesiredProfile,
			"sensors":         sensors,
		}
		body, _ := json.Marshal(payload)
		url := strings.TrimRight(cfg.ServerURL, "/") + "/api/v1/telemetry"
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("server returned %s", resp.Status)
		}
		return nil
	}

	if *once {
		if err := send(); err != nil {
			log.Fatalf("send telemetry: %v", err)
		}
		log.Println("telemetry sent successfully")
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("pfc-agent started (vm=%s, os=%s, server=%s, enabled=%v)", cfg.VMName, runtime.GOOS, cfg.ServerURL, cfg.Enabled)
	if err := send(); err != nil {
		log.Printf("telemetry error: %v", err)
	}

	ticker := time.NewTicker(time.Duration(cfg.IntervalS) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("pfc-agent stopping")
			return
		case <-ticker.C:
			if err := send(); err != nil {
				log.Printf("telemetry error: %v", err)
			}
		}
	}
}
