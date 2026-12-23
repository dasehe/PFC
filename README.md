# PFC — Proxmox Fan Control

**PFC** is a lightweight, hardware-agnostic fan and thermal management system for **Proxmox VE** (and Linux hosts) with optional multi-OS VM telemetry agents (**Windows** and **Linux**) and an embedded **FanControl-style Web UI**.

The host runs autonomously at all times. When a VM is active and configured to report telemetry (such as a passthrough GPU temperature or gaming state), Proxmox ingests those metrics over the internal bridge network with an automatic TTL watchdog. If the VM is powered off, disconnected, or disabled, Proxmox seamlessly falls back to host-only sensors.

---

## Key Features

- **Hardware-Agnostic (`hwmon` + optional IPMI)**: Auto-discovers `/sys/class/hwmon/*` controllers and sensors across motherboards (Nuvoton `nct67xx`, ITE `it87`, Dell `dell_smm`, AMD `k10temp`, Intel `coretemp`, NVMe, etc.).
- **Host-Autonomous & Fail-Safe**: Runs as a native `systemd` service on Proxmox. Restores BIOS fan control (`pwm*_enable = 2`) on clean shutdown/error and forces emergency cooling above critical temperature thresholds.
- **VM-Assisted Cooling (Multi-OS)**: Lightweight `pfc-agent` for Windows and Linux VMs reports passthrough GPU temperatures, guest load, or desired profile overrides to the Proxmox host.
- **Configurable Modes**:
  - `bios`: Hand control back to motherboard BIOS/EC.
  - `host`: Autonomous Proxmox curves using host sensors only.
  - `vm-assisted`: Incorporates live VM telemetry (with automatic TTL fallback to `host`).
  - `manual`: Direct fixed PWM override for testing.
- **FanControl-Style Embedded Web UI**: Served directly by the Proxmox server—accessible from any OS or browser without installing desktop software:
  - Interactive drag-and-drop fan curves (`°C → % PWM`)
  - Hysteresis, step-up / step-down ramp rate limiting, and response delay
  - Mixed curves (`Max`, `Average`, `Weighted`) combining host + VM sensors
  - One-click profiles & modes (e.g. *Silent*, *Balanced*, *Gaming*)
- **Single-Binary Go Architecture**: Zero runtime dependencies, minimal memory/CPU footprint (~10–20 MB RAM, <0.5% CPU).
- **One-Line Git Installers** *(planned)*: Simple single-command installation for Proxmox/Linux servers and Windows/Linux VM agents.

---

## Planned Installation (One-Line Commands)

> **Note:** Installers will be available once Phase 4 (Releases & Packaging) is complete.

- **Proxmox / Linux Server**:
  ```bash
  curl -fsSL https://raw.githubusercontent.com/dasehe/pfc/main/scripts/install-server.sh | bash
  ```
- **Linux VM Agent**:
  ```bash
  curl -fsSL https://raw.githubusercontent.com/dasehe/pfc/main/scripts/install-agent.sh | bash
  ```
- **Windows VM Agent (PowerShell)**:
  ```powershell
  irm https://raw.githubusercontent.com/dasehe/pfc/main/scripts/install-agent.ps1 | iex
  ```

---

## Documentation

- [Architecture & Protocol](docs/ARCHITECTURE.md)
- [Hardware & OS Compatibility](docs/HARDWARE_COMPATIBILITY.md)
- [Installer Design](docs/INSTALLER_DESIGN.md)
- [Project Roadmap](docs/ROADMAP.md)

---

## Planned Repository Structure

```text
pfc/
├── cmd/
│   ├── pfc-server/        # Proxmox/Linux daemon + embedded Web UI
│   └── pfc-agent/         # Multi-OS VM telemetry agent (Windows/Linux)
├── internal/
│   ├── hwmon/             # Linux sysfs hwmon discovery & PWM control
│   ├── engine/            # Curve evaluation, hysteresis, ramp-up/down, fail-safe
│   ├── api/               # REST/WebSocket API & auth
│   ├── config/            # YAML/TOML config & persistence
│   └── telemetry/         # Guest sensor collectors (Windows/Linux)
├── web/                   # Embedded FanControl-style Web UI
├── scripts/               # One-line installers & systemd/service templates
└── docs/                  # Architecture, compatibility, and roadmap
```

## License

Copyright (C) 2026 dasehe. PFC is free software under the [GNU Affero General Public License v3 or later](LICENSE): use it, study it, change it and share it.
Whoever distributes it, or offers a modified version over a network, must publish the source under the same licence. See [NOTICE](NOTICE).
