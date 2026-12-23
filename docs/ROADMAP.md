# Project Roadmap

## Phase 1 — Core Server & Hardware Engine (Go)
- [ ] Initialize Go module (`github.com/dasehe/pfc`) and project layout.
- [ ] Implement `internal/hwmon`: device discovery by stable sysfs path, sensor reading, safe PWM write/restore.
- [ ] Implement `internal/engine`:
  - Piecewise linear fan curves
  - Mixed sensors (`max`, `avg`)
  - Hysteresis & ramp-up / ramp-down smoothing
  - Critical temperature fail-safe & clean BIOS restore on exit
- [ ] YAML configuration loader/saver (`/etc/pfc/config.yaml`).

## Phase 2 — API & Embedded FanControl-Style Web UI
- [ ] Implement REST + WebSocket API (`internal/api`) with Bearer token auth.
- [ ] Build lightweight embedded Web UI (`web/`):
  - Live sensor & fan RPM dashboard
  - Interactive drag-and-drop curve editor
  - Hysteresis, step-up/down delay, and minimum PWM controls
  - Mode selector (`bios`, `host`, `vm-assisted`, `manual`) and named profiles

## Phase 3 — Multi-OS VM Telemetry Agent (`pfc-agent`)
- [ ] Implement shared HTTP/JSON telemetry client with TTL heartbeat.
- [ ] Linux guest collector (`hwmon`, `amdgpu`, `nvidia-smi`).
- [ ] Windows guest collector (passthrough GPU temperature, service wrapper).
- [ ] Watchdog integration in `pfc-server` (automatic fallback to `host` mode on VM disconnect/timeout).

## Phase 4 — Packaging & One-Line Installers
- [ ] GitHub Actions workflow to cross-compile `pfc-server` (Linux amd64/arm64) and `pfc-agent` (Windows amd64, Linux amd64/arm64) with SHA256 checksums.
- [ ] `scripts/install-server.sh` (Proxmox/Linux).
- [ ] `scripts/install-agent.sh` (Linux VM).
- [ ] `scripts/install-agent.ps1` (Windows VM).

## Phase 5 — Extensions
- [ ] Optional IPMI backend for enterprise server hardware.
- [ ] Optional lightweight tray icon for Windows/Linux to toggle VM-assisted mode or switch profiles in one click.
