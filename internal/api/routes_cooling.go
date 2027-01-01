// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/autosetup"
	"github.com/dasehe/pfc/internal/config"
	"github.com/dasehe/pfc/internal/engine"
	"github.com/dasehe/pfc/internal/telemetry"
)

// Routes for sensors, fans, curves and guests.
func (s *Server) coolingRoutes() {
	s.mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"version": s.version,
			"host":    host,
		})
	})

	s.mux.Handle("GET /api/v1/autosetup/diagnose", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, autosetup.Diagnose(s.hw))
	})))

	s.mux.Handle("POST /api/v1/autosetup/install-driver", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ActionID string `json:"action_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ActionID == "" {
			writeError(w, http.StatusBadRequest, "action_id is required")
			return
		}
		if s.defaultPasswordBlocks(w) {
			return
		}
		out, err := autosetup.RunAction(r.Context(), body.ActionID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":     false,
				"error":  err.Error(),
				"output": out,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"output": out,
			"report": autosetup.Diagnose(s.hw),
		})
	})))

	s.mux.Handle("POST /api/v1/autosetup/start", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body engine.AutoSetupOptions
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.InstallDrivers && s.defaultPasswordBlocks(w) {
			return
		}
		if err := s.eng.StartAutoSetup(body); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.eng.AutoSetupStatus())
	})))

	s.mux.Handle("POST /api/v1/autosetup/stop", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.eng.StopAutoSetup()
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
	})))

	s.mux.Handle("GET /api/v1/autosetup/status", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := s.eng.AutoSetupStatus()
		if st == nil {
			writeJSON(w, http.StatusOK, map[string]any{"active": false, "done": false, "log": []string{}})
			return
		}
		writeJSON(w, http.StatusOK, st)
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
		cfg.Server.AuthToken = ""        // never leak token in GET config
		cfg.Server.AuthPasswordHash = "" // never leak password hash
		cfg.Server.Users = nil           // never leak user password hashes
		stripSecrets(&cfg)
		if _, role, _ := s.authenticatedUser(r); role != config.RoleAdmin {
			cfg.Alerts = alerts.Settings{} // notification URLs can embed secrets
		}
		writeJSON(w, http.StatusOK, cfg)
	})))

	s.mux.Handle("PUT /api/v1/config", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var next config.Config
		if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.eng.UpdateConfig(&next); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
	})))

	s.mux.Handle("POST /api/v1/mode", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode config.Mode `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.eng.SetMode(body.Mode); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		s.eng.Step(time.Now())
		writeJSON(w, http.StatusOK, map[string]any{"mode": s.eng.Config().Mode})
	})))

	s.mux.Handle("POST /api/v1/fans/calibrate", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			FanID string `json:"fan_id"`
			Stop  bool   `json:"stop"`
		}
		err := json.NewDecoder(r.Body).Decode(&body)
		if err == nil && body.Stop {
			s.eng.StopCalibrate()
			writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
			return
		}
		if err != nil || body.FanID == "" {
			writeError(w, http.StatusBadRequest, "fan_id is required")
			return
		}
		if err := s.eng.StartCalibrate(body.FanID); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "calibrating", "fan_id": body.FanID})
	})))

	s.mux.Handle("GET /api/v1/loadtest", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.eng.LoadTestStatus())
	})))

	s.mux.Handle("POST /api/v1/loadtest", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Curve config.CurveConfig `json:"curve"`
			Fans  []string           `json:"fans"`
			Stop  bool               `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Stop {
			s.eng.StopLoadTest()
		} else if err := s.eng.StartLoadTest(body.Curve, body.Fans); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.eng.LoadTestStatus())
	})))

	s.mux.Handle("GET /api/v1/influence", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.eng.InfluenceStatus())
	})))

	s.mux.Handle("POST /api/v1/influence", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			CPULoad bool `json:"cpu_load"`
			Stop    bool `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Stop {
			s.eng.StopInfluence()
		} else if err := s.eng.StartInfluence(body.CPULoad); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.eng.InfluenceStatus())
	})))

	s.mux.Handle("GET /api/v1/airflow", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"options": s.eng.AirflowOptions()})
	})))

	s.mux.Handle("POST /api/v1/fans/identify", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	s.mux.Handle("POST /api/v1/vms", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	s.mux.Handle("DELETE /api/v1/vms/{name}", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if err := s.eng.RemoveVM(name); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": name})
	})))

	// Dust blow-out.
	s.mux.Handle("GET /api/v1/cleaning", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.eng.CleaningStatus())
	})))
	s.mux.Handle("POST /api/v1/cleaning", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stop bool `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Stop {
			s.eng.StopCleaning()
		} else if err := s.eng.StartCleaning(); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.eng.CleaningStatus())
	})))

	// AutoTune: the slowest speeds that still cool, as a new profile.
	s.mux.Handle("GET /api/v1/autotune", s.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.eng.AutoTuneStatus())
	})))
	s.mux.Handle("POST /api/v1/autotune", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Base    string `json:"base"`
			CPULoad bool   `json:"cpu_load"`
			Stop    bool   `json:"stop"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.Stop {
			s.eng.StopAutoTune()
		} else if err := s.eng.StartAutoTune(body.Base, body.CPULoad); err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.eng.AutoTuneStatus())
	})))

	s.mux.Handle("POST /api/v1/gpus/control", s.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			config.GPUControlConfig
			Curve *config.CurveConfig `json:"curve"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctrl := body.GPUControlConfig
		if ctrl.ID == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		ctrl, err := s.eng.SetGPUControl(ctrl, body.Curve)
		if err != nil {
			writeError(w, errStatus(err), err.Error())
			return
		}
		s.eng.Step(time.Now())
		writeJSON(w, http.StatusOK, ctrl)
	})))

	s.mux.Handle("POST /api/v1/telemetry", s.telemetryAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			VMName     string              `json:"vm_name"`
			OS         string              `json:"os"`
			Arch       string              `json:"arch"`
			Version    string              `json:"version"`
			TTLSeconds int                 `json:"ttl_seconds"`
			Sensors    []engine.VMSensor   `json:"sensors"`
			GPUs       []telemetry.GPUInfo `json:"gpus"`
			CPUPct     *int                `json:"cpu_pct"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if body.VMName == "" {
			writeError(w, http.StatusBadRequest, "vm_name is required")
			return
		}
		body.VMName = config.CleanName(body.VMName)
		if bound, ok := r.Context().Value(vmKey{}).(string); ok && bound != body.VMName {
			writeError(w, http.StatusForbidden, "this token belongs to another VM: "+bound)
			return
		}
		// A VM that has its own token is not impersonated with the shared one.
		if _, own := r.Context().Value(vmKey{}).(string); !own && s.hasOwnToken(body.VMName) {
			writeError(w, http.StatusForbidden, "this VM must use its own token")
			return
		}
		ttl := time.Duration(body.TTLSeconds) * time.Second
		s.eng.IngestTelemetry(body.VMName, body.OS, body.Arch, body.Version, ttl, body.Sensors, body.GPUs, time.Now())
		s.eng.IngestLoad(body.VMName, body.CPUPct)

		resp := map[string]any{"status": "accepted"}
		if gt := s.eng.GPUTargetsForVM(body.VMName); len(gt) > 0 {
			resp["gpu_targets"] = gt
		}
		arch := body.Arch
		if arch == "" {
			arch = "amd64"
		}
		if target := s.agentUpdate(body.VMName, body.OS, arch, body.Version); target != nil {
			resp["update"] = target
		}
		writeJSON(w, http.StatusOK, resp)
	})))
}
