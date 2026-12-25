# Project Roadmap

## Phase 1 — Core Server & Hardware Engine (Go)
- [x] Initialize Go module (`github.com/dasehe/pfc`) and project layout.
- [x] Implement `internal/hwmon`: device discovery by stable sysfs path, sensor reading, safe PWM write/restore.
- [x] Implement `internal/engine`:
  - Piecewise linear fan curves
  - Mixed sensors (`max`, `avg`)
  - Hysteresis & ramp-up / ramp-down smoothing
  - Critical temperature fail-safe & clean BIOS restore on exit
- [x] JSON configuration loader/saver (`/etc/pfc/config.json`).

## Phase 2 — API & Embedded FanControl-Style Web UI
- [x] Implement REST API (`internal/api`) with Bearer token auth.
- [x] Build lightweight embedded Web UI (`web/`):
  - Live sensor & fan RPM dashboard
  - Interactive drag-and-drop curve editor
  - Hysteresis, step-up/down delay, and minimum PWM controls
  - Mode selector (`bios`, `host`, `vm-assisted`, `manual`) and named profiles

## Phase 3 — Multi-OS VM Telemetry Agent (`pfc-agent`)
- [x] Implement shared HTTP/JSON telemetry client with TTL heartbeat.
- [x] Linux guest collector (`hwmon`, `amdgpu`, `nvidia-smi`).
- [x] Windows guest collector (passthrough GPU temperature, service wrapper).
- [x] Watchdog integration in `pfc-server` (automatic fallback to `host` mode on VM disconnect/timeout).

## Phase 4 — Packaging & One-Line Installers
- [x] GitHub Actions workflow to cross-compile `pfc-server` (Linux amd64/arm64) and `pfc-agent` (Windows amd64, Linux amd64/arm64) with SHA256 checksums.
- [x] `scripts/install-server.sh` (Proxmox/Linux).
- [x] `scripts/install-agent.sh` (Linux VM).
- [x] `scripts/install-agent.ps1` (Windows VM).

## Phase 5 — Extensions
- [ ] Optional IPMI backend for enterprise server hardware.
- [ ] Optional lightweight tray icon for Windows/Linux to toggle VM-assisted mode or switch profiles in one click.

## Pending
- [x] Safety paths validated on real hardware (Nuvoton NCT6798, ITE IT8689, Dell SMM, nouveau; AMD and NVIDIA guests).
- [x] AMD GPU fan control from a Windows service with nobody signed in (ADL Overdrive8).
- [ ] HTTPS in the server.
- [ ] Apply a guest `desired_profile` (opt-in per VM).
- [ ] Split `web/index.html` and `internal/api/api.go`.
