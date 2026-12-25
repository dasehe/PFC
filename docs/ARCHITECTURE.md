# Architecture — PFC (Proxmox Fan Control)

## 1. Design Goals

1. **Host-first reliability**: Cooling must never depend on a running VM. The Proxmox host owns hardware access, curve execution, and thermal safety.
2. **Hardware portability**: Works across consumer and server motherboards via standard Linux `hwmon` (`sysfs`), with an extensible backend interface for IPMI or vendor quirks.
3. **OS-agnostic guest integration**: Any VM (Windows, Linux, etc.) can report telemetry using a uniform HTTP/JSON contract over the internal Proxmox bridge (`vmbr0`).
4. **Minimal footprint**: Written in Go, compiled to static binaries with the Web UI embedded via `go:embed`.

---

## 2. System Layers

### Layer 1: Hardware Abstraction (`internal/hwmon`)
- Scans `/sys/class/hwmon/hwmon*` on startup and exposes:
  - **Temperature inputs** (`temp*_input`, `temp*_label`)
  - **Fan tachometers** (`fan*_input`, `fan*_label`)
  - **PWM outputs** (`pwm*`, `pwm*_enable`)
- Maps stable device identifiers (driver name + PCI/platform path + channel) rather than volatile `hwmonN` indices that can shift across reboots.
- Supports safe mode switching:
  - `pwm*_enable = 1` for manual/software curve control
  - the original `pwm*_enable` value (for example `5`, Smart Fan IV on Nuvoton chips) to hand control back

### Layer 2: Thermal Engine & Watchdog (`internal/engine`)
Runs a deterministic control loop (default tick: `1000 ms`):

1. **Sensor Ingestion**:
   - Reads local `hwmon` temperatures.
   - Reads active VM telemetry entries whose `expires_at > now` (TTL watchdog, default `10s`). Expired VM sensors are marked `stale` and excluded from `Max`/`Avg` mixes.
2. **Curve Evaluation**:
   - Piecewise linear interpolation over sorted `(temp_c, pwm_percent)` points.
   - Supports **Mixed Curves**: `max(sensor_a, sensor_b, ...)`, `avg(...)`, or weighted combinations.
3. **Hysteresis & Ramp Smoothing**:
   - **Hysteresis (`°C`)**: Prevents oscillation around curve thresholds by requiring temperature to drop by `hysteresis` degrees before reducing target PWM.
   - **Ramp-Up / Ramp-Down (`%/sec` or delay)**: Allows fast response to rising temperatures while smoothing fan spin-down to avoid acoustic pulsing.
4. **Fail-Safe Guardrails**:
   - If any critical sensor exceeds `critical_temp_c` (e.g., `85°C`), immediately overrides affected fans to `100%`.
   - The mode each channel had before the first write is stored in `/run/pfc/pwm_original.json` and restored on `SIGTERM` / `SIGINT`, or by `pfc-server -restore` after a crash.

### Layer 3: Central Server & Embedded Web UI (`internal/api`, `web/`)
- Single HTTP(S) server on the Proxmox host (configurable bind address, e.g., internal bridge IP on port `9876`).
- **Authentication**:
  - Bearer token (`Authorization: Bearer <token>`) for VM agents and automation.
  - Session/token login for the Web UI.
- **Operating Modes**:
  - `bios`: Releases all PWM channels back to BIOS (`pwm*_enable = 2`).
  - `host`: Uses host sensors only (ignores VM telemetry even if VMs are online).
  - `vm-assisted`: Uses host + active VM telemetry (falls back to `host` automatically when VMs are offline/expired).
  - `manual`: Fixed PWM overrides per channel for diagnostics.

### Layer 4: Multi-OS VM Agent (`cmd/pfc-agent`)
- Lightweight background service/daemon running inside a VM.
- Configurable via local config file or CLI flags (`server_url`, `token`, `vm_id`, `interval`, `enabled`).
- Periodically posts guest metrics to `POST /api/v1/telemetry`.
- Can optionally be toggled on/off from the guest without touching the Proxmox host.

---

## 3. API Specification (Draft)

The configuration is JSON (`/etc/pfc/config.json`) and the Web UI polls over HTTP.

### Host & Sensor Endpoints
- `GET /api/v1/status` — Host mode, uptime, active profile, connected VMs, fail-safe state.
- `GET /api/v1/hardware` — Discovered `hwmon` devices, sensors, fans, and PWM channels.
- `GET /api/v1/curves` / `PUT /api/v1/curves/{id}` — List and update fan curves (points, hysteresis, ramp-up/down).
- `GET /api/v1/profiles` / `POST /api/v1/profiles/{id}/activate` — Switch active fan profile or global mode (`bios`, `host`, `vm-assisted`, `manual`).

### VM Telemetry Endpoint
`POST /api/v1/telemetry`
```json
{
  "vm_name": "gaming-vm",
  "os": "windows",
  "ttl_seconds": 10,
  "desired_profile": "gaming",
  "sensors": [
    {
      "id": "gpu_edge",
      "label": "GPU Edge",
      "temp_c": 68.5
    },
    {
      "id": "gpu_hotspot",
      "label": "GPU Hotspot",
      "temp_c": 81.0
    }
  ]
}
```

- `desired_profile` is accepted and reported, but not applied yet: a guest cannot change the host profile.
- If `ttl_seconds` elapses without a new heartbeat, Proxmox marks the VM offline and drops its sensors from active curve calculations.
