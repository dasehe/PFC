// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package main

import (
	"context"
	"crypto/tls"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/api"
	"github.com/dasehe/pfc/internal/autosetup"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/history"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/pve"
	"github.com/dasehe/pfc/internal/sessions"
	"github.com/dasehe/pfc/internal/tlsutil"
	"github.com/dasehe/pfc/web"
)

// Version is injected at build time via -ldflags "-X main.Version=...".
var Version = "v0.0.0-dev"

func main() {
	cfgPath := flag.String("config", "/etc/pfc/config.json", "Path to PFC JSON configuration")
	hwmonDir := flag.String("hwmon", hwmon.DefaultBaseDir, "Path to sysfs hwmon directory")
	listenOverride := flag.String("listen", "", "Optional listen address override")
	statePath := flag.String("state", "/run/pfc/pwm_original.json", "Where the original fan modes are remembered until reboot")
	historyPath := flag.String("history", "/var/lib/pfc/history.json", "Where the chart history is kept")
	restore := flag.Bool("restore", false, "Give fans back to their original mode and exit (used by systemd after a crash)")
	provision := flag.Bool("provision", false, "Install the drivers and packages this machine needs, then exit (used by the installer)")
	unprovision := flag.Bool("unprovision", false, "Remove the drivers PFC installed, then exit")
	repair := flag.Bool("repair", false, "Rebuild the fan driver if the running kernel lacks it, then exit (run by systemd before start)")
	flag.Parse()

	hw := hwmon.NewManager(*hwmonDir)
	say := func(m string) { log.Print(m) }
	if *provision {
		if err := autosetup.Provision(context.Background(), hw, say); err != nil {
			log.Fatalf("provision: %v", err)
		}
		return
	}
	if *repair {
		if err := autosetup.Repair(context.Background(), hw, say); err != nil {
			log.Fatalf("repair: %v", err)
		}
		return
	}
	if *unprovision {
		autosetup.Unprovision(context.Background(), say)
		return
	}
	if err := hw.SetStatePath(*statePath); err != nil {
		log.Printf("warning: cannot read %s: %v", *statePath, err)
	}
	if *restore {
		if err := hw.RestoreAll(); err != nil {
			log.Fatalf("restore fans: %v", err)
		}
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}
	if *listenOverride != "" {
		cfg.Server.ListenAddr = *listenOverride
	}

	for _, name := range autosetup.Conflicts() {
		log.Printf("warning: %s is active and may fight PFC for the fans; disable it", name)
	}
	eng := engine.New(cfg, *cfgPath, hw)
	eng.SeedDefaultCurve()
	eng.Step(time.Now())

	hist := history.Open(*historyPath)
	eng.SetSessions(sessions.Open(filepath.Join(filepath.Dir(*historyPath), "sessions")))
	eng.Observe(alerts.New(eng.AlertSettings), hist)
	guests := pve.New()
	eng.SetVMPower(guests.State)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := api.NewServer(eng, hw, web.FS, Version, stop)

	httpSrv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		ticker := time.NewTicker(time.Duration(min(max(cfg.PollIntervalS, 1), 10)) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				eng.Step(now)
				sdNotify("WATCHDOG=1")
			}
		}
	}()

	go guests.Run(ctx)
	eng.StartFirstSetup()

	handler := httpSrv.Handler
	var tlsSrv *http.Server
	if cfg.Server.TLS.Enabled {
		t := api.TLSDefaults(cfg.Server.TLS, filepath.Dir(*cfgPath))
		cert, err := tlsutil.Ensure(t.CertFile, t.KeyFile)
		if err != nil {
			log.Printf("HTTPS disabled: %v", err) // HTTP stays up so it can be fixed
		} else {
			tlsSrv = &http.Server{Addr: t.Addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second,
				TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
			go func() {
				log.Printf("HTTPS on %s, certificate SHA-256 %s", t.Addr, tlsutil.Fingerprint(cert))
				if err := tlsSrv.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
					log.Fatalf("https server: %v", err)
				}
			}()
			if t.HTTPSOnly {
				_, port, _ := net.SplitHostPort(t.Addr)
				httpSrv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/api/v1/health" {
						handler.ServeHTTP(w, r)
						return
					}
					host, _, err := net.SplitHostPort(r.Host)
					if err != nil {
						host = r.Host
					}
					if r.Method != http.MethodGet || strings.HasPrefix(r.URL.Path, "/api/") {
						http.Error(w, "use HTTPS on port "+port, http.StatusUpgradeRequired)
						return
					}
					http.Redirect(w, r, "https://"+net.JoinHostPort(host, port)+r.URL.RequestURI(), http.StatusTemporaryRedirect)
				})
			}
		}
	}

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Minute):
				if err := hist.Save(); err != nil {
					log.Printf("history: %v", err)
				}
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
	if tlsSrv != nil {
		_ = tlsSrv.Shutdown(shutCtx)
	}
	_ = hist.Save()
	eng.Shutdown()
}

// sdNotify sends a state message to systemd when the unit asks for it.
func sdNotify(state string) {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return
	}
	conn, err := net.Dial("unixgram", addr)
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = conn.Write([]byte(state))
}
