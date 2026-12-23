// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"crypto/subtle"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/hwmon"
	"github.com/dasehe/pfc/internal/telemetry"
	"github.com/dasehe/pfc/internal/updater"
)

type Server struct {
	eng          *engine.Engine
	hw           *hwmon.Manager
	mux          *http.ServeMux
	version      string
	onExit       func()
	agentMu      sync.RWMutex
	agentTargets map[string]*updater.ReleaseInfo // "os/arch" -> target release
}

const agentTargetsFile = "/etc/pfc/agent_targets.json"

func NewServer(eng *engine.Engine, hw *hwmon.Manager, webFS fs.FS, version string, onExit func()) *Server {
	s := &Server{
		eng:          eng,
		hw:           hw,
		mux:          http.NewServeMux(),
		version:      version,
		onExit:       onExit,
		agentTargets: map[string]*updater.ReleaseInfo{},
	}
	if b, err := os.ReadFile(agentTargetsFile); err == nil {
		_ = json.Unmarshal(b, &s.agentTargets)
	}
	s.routes(webFS)
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes(webFS fs.FS) {
	s.mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.version})
	})

	s.mux.Handle("GET /api/v1/update/check", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch := r.URL.Query().Get("channel")
		devRel, devErr := updater.Check(updater.DefaultRepo, "dev")
		stableRel, stableErr := updater.Check(updater.DefaultRepo, "stable")
		if ch != "" {
			rel := stableRel
			err := stableErr
			if ch == "dev" {
				rel = devRel
				err = devErr
			}
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"current_version": s.version,
				"channel":         ch,
				"latest":          rel,
				"dev":             devRel,
				"stable":          stableRel,
			})
			return
		}

		type agentStatus struct {
			VMName         string               `json:"vm_name"`
			OS             string               `json:"os"`
			Arch           string               `json:"arch"`
			CurrentVersion string               `json:"current_version"`
			Dev            *updater.ReleaseInfo `json:"dev,omitempty"`
			Stable         *updater.ReleaseInfo `json:"stable,omitempty"`
		}
		agents := []agentStatus{}
		for _, vm := range s.eng.Status().VMs {
			arch := vm.Arch
			if arch == "" {
				arch = "amd64"
			}
			asset := updater.AssetName("pfc-agent", vm.OS, arch)
			aDev, _ := updater.CheckAsset(updater.DefaultRepo, "dev", asset)
			aStable, _ := updater.CheckAsset(updater.DefaultRepo, "stable", asset)
			agents = append(agents, agentStatus{
				VMName:         vm.VMName,
				OS:             vm.OS,
				Arch:           arch,
				CurrentVersion: vm.Version,
				Dev:            aDev,
				Stable:         aStable,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"server": map[string]any{
				"current_version": s.version,
				"dev":             devRel,
				"stable":          stableRel,
			},
			"agents": agents,
		})
	})))

	s.mux.Handle("POST /api/v1/update", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Channel string `json:"channel"`
			Target  string `json:"target"` // "server", "agents", or "all" (default)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Channel != "dev" {
			body.Channel = "stable"
		}
		if body.Target == "" {
			body.Target = "all"
		}

		updatedAgents := map[string]string{}
		if body.Target == "agents" || body.Target == "all" {
			vms := s.eng.Status().VMs
			s.agentMu.Lock()
			for _, vm := range vms {
				arch := vm.Arch
				if arch == "" {
					arch = "amd64"
				}
				asset := updater.AssetName("pfc-agent", vm.OS, arch)
				if rel, err := updater.CheckAsset(updater.DefaultRepo, body.Channel, asset); err == nil {
					s.agentTargets[vm.OS+"/"+arch] = rel
					updatedAgents[vm.VMName] = rel.TagName
				}
			}
			if b, err := json.MarshalIndent(s.agentTargets, "", "  "); err == nil {
				_ = os.WriteFile(agentTargetsFile, b, 0o600)
			}
			s.agentMu.Unlock()
		}

		if body.Target == "agents" {
			writeJSON(w, http.StatusOK, map[string]any{"agent_targets": updatedAgents, "restarting": false})
			return
		}

		rel, err := updater.Check(updater.DefaultRepo, body.Channel)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		if err := updater.Apply(rel); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"updated_to": rel.TagName, "agent_targets": updatedAgents, "restarting": true})
		if s.onExit != nil {
			go func() {
				time.Sleep(500 * time.Millisecond)
				s.onExit()
			}()
		}
	})))

	s.mux.Handle("GET /api/v1/status", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.eng.Status())
	})))

	s.mux.Handle("GET /api/v1/hardware", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		snap, err := s.hw.Discover()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, snap)
	})))

	s.mux.Handle("GET /api/v1/config", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.eng.Config()
		cfg.Server.AuthToken = "" // never leak token in GET config
		writeJSON(w, http.StatusOK, cfg)
	})))

	s.mux.Handle("PUT /api/v1/config", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var next config.Config
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.eng.UpdateConfig(&next); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
	})))

	s.mux.Handle("POST /api/v1/mode", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode config.Mode `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		switch body.Mode {
		case config.ModeBIOS, config.ModeHost, config.ModeVMAssisted, config.ModeManual:
		default:
			writeError(w, http.StatusBadRequest, "invalid mode")
			return
		}
		if err := s.eng.SetMode(body.Mode); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mode": body.Mode})
	})))

	s.mux.Handle("POST /api/v1/profiles", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		if body.ID == "" {
			body.ID = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(body.Name), " ", "-"))
		}
		prof, err := s.eng.SaveProfile(body.ID, body.Name)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, prof)
	})))

	s.mux.Handle("DELETE /api/v1/profiles/{id}", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.eng.DeleteProfile(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
	})))

	s.mux.Handle("POST /api/v1/profiles/{id}/activate", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := s.eng.ActivateProfile(id); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"active_profile": id})
	})))

	s.mux.Handle("POST /api/v1/fans/calibrate", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			FanID string `json:"fan_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.FanID == "" {
			writeError(w, http.StatusBadRequest, "fan_id is required")
			return
		}
		if err := s.eng.StartCalibrate(body.FanID); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "calibrating", "fan_id": body.FanID})
	})))

	s.mux.Handle("POST /api/v1/fans/identify", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Driver     string `json:"driver"`
			DevicePath string `json:"device_path"`
			PWMChannel int    `json:"pwm_channel"`
			TestPWM    int    `json:"test_pwm"`
			DurationS  int    `json:"duration_s"`
			Stop       bool   `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Stop {
			s.eng.StopIdentify()
			writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
			return
		}
		if body.Driver == "" || body.PWMChannel <= 0 {
			writeError(w, http.StatusBadRequest, "driver and pwm_channel are required")
			return
		}
		dur := time.Duration(body.DurationS) * time.Second
		s.eng.StartIdentify(body.Driver, body.DevicePath, body.PWMChannel, body.TestPWM, dur, time.Now())
		writeJSON(w, http.StatusOK, s.eng.Status().Identify)
	})))

	s.mux.Handle("POST /api/v1/vms", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var vm config.VMConfig
		if err := json.NewDecoder(r.Body).Decode(&vm); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if vm.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required")
			return
		}
		if err := s.eng.UpsertVM(vm); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, vm)
	})))

	s.mux.Handle("DELETE /api/v1/vms/{name}", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if err := s.eng.RemoveVM(name); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": name})
	})))

	s.mux.Handle("POST /api/v1/gpus/control", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ctrl config.GPUControlConfig
		if err := json.NewDecoder(r.Body).Decode(&ctrl); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if ctrl.ID == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		if err := s.eng.SetGPUControl(ctrl); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.eng.Step(time.Now())
		writeJSON(w, http.StatusOK, ctrl)
	})))

	s.mux.Handle("POST /api/v1/telemetry", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			VMName         string              `json:"vm_name"`
			OS             string              `json:"os"`
			Arch           string              `json:"arch"`
			Version        string              `json:"version"`
			TTLSeconds     int                 `json:"ttl_seconds"`
			DesiredProfile string              `json:"desired_profile"`
			Sensors        []engine.VMSensor   `json:"sensors"`
			GPUs           []telemetry.GPUInfo `json:"gpus"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.VMName == "" {
			writeError(w, http.StatusBadRequest, "vm_name is required")
			return
		}
		ttl := time.Duration(body.TTLSeconds) * time.Second
		s.eng.IngestTelemetry(body.VMName, body.OS, body.Arch, body.Version, body.DesiredProfile, ttl, body.Sensors, body.GPUs, time.Now())

		resp := map[string]any{"status": "accepted"}
		if gt := s.eng.GPUTargetsForVM(body.VMName); len(gt) > 0 {
			resp["gpu_targets"] = gt
		}
		arch := body.Arch
		if arch == "" {
			arch = "amd64"
		}
		s.agentMu.RLock()
		target := s.agentTargets[body.OS+"/"+arch]
		s.agentMu.RUnlock()
		if target != nil && target.TagName != "" && target.TagName != body.Version {
			resp["update"] = target
		}
		writeJSON(w, http.StatusOK, resp)
	})))

	if webFS != nil {
		fsHandler := http.FileServer(http.FS(webFS))
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			fsHandler.ServeHTTP(w, r)
		})
	}
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvCfg := s.eng.Config().Server
		if srvCfg.NoAuth || srvCfg.AuthToken == "" {
			next.ServeHTTP(w, r)
			return
		}
		token := srvCfg.AuthToken
		hdr := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(hdr, prefix) {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		got := strings.TrimPrefix(hdr, prefix)
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeError(w, http.StatusUnauthorized, "invalid token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
