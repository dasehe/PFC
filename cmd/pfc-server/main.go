// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dasehe/pfc/internal/api"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/web"
)

// Version is injected at build time via -ldflags "-X main.Version=...".
var Version = "v0.0.0-dev"

func main() {
	cfgPath := flag.String("config", "/etc/pfc/config.json", "Path to PFC JSON configuration")
	hwmonDir := flag.String("hwmon", hwmon.DefaultBaseDir, "Path to sysfs hwmon directory")
	listenOverride := flag.String("listen", "", "Optional listen address override")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}
	if *listenOverride != "" {
		cfg.Server.ListenAddr = *listenOverride
	}

	hw := hwmon.NewManager(*hwmonDir)
	eng := engine.New(cfg, *cfgPath, hw)
	eng.Step(time.Now())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := api.NewServer(eng, hw, web.FS, Version, stop)

	httpSrv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		ticker := time.NewTicker(time.Duration(cfg.PollIntervalS) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				eng.Step(now)
			}
		}
	}()

	go func() {
		log.Printf("pfc-server listening on %s (mode=%s)", cfg.Server.ListenAddr, cfg.Mode)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down, restoring BIOS fan control...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	eng.Shutdown()
}
