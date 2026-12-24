# PFC — Proxmox Fan Control

**PFC** is a lightweight, hardware-agnostic fan and thermal management system for **Proxmox VE** (and Linux hosts) with optional multi-OS VM telemetry agents (**Windows** and **Linux**) and an embedded **FanControl-style Web UI**.

The host runs autonomously at all times. When a VM is active and configured to report telemetry (such as passthrough GPU temperatures), Proxmox ingests those metrics over the internal bridge network with an automatic TTL watchdog. If the VM is powered off or disconnects, Proxmox seamlessly falls back to host-only sensors.

---

## Key Features

- **Hardware-Agnostic (`hwmon`)**: Auto-discovers `/sys/class/hwmon/*` controllers and sensors by stable `(driver, device_path)` across motherboards (`nct6775`/`nct6798`, `it87`, `dell_smm`, `k10temp`, `coretemp`, `nvme`, `nouveau`, `amdgpu`).
- **Host-Autonomous & Fail-Safe**: Runs as a native `systemd` service. Restores BIOS/EC fan control (`pwm*_enable = 2`) on shutdown and enforces emergency cooling above the configured critical temperature.
- **VM-Assisted Cooling & GPU Monitoring**: Silent single-binary `pfc-agent` for Windows (`-H=windowsgui`, no console window) and Linux VMs reports GPU edge/hotspot temperatures, fan RPM/%, and supports optional GPU fan control directives (Auto/Zero-RPM, Manual %, or Curve).
- **Fan Discovery & Calibration**:
  - **Identify / Auto-Identify All**: Temporarily pulse individual PWM channels to locate physical fans and assign friendly aliases.
  - **Auto-Calibrate**: Sweeps down (coarse + 1% fine steps) to detect the true minimum sustaining speed (`stop_pwm`), then sweeps up from `0 RPM` to detect the reliable kickstart value (`start_pwm`).
- **Embedded FanControl-Style Web UI**:
  - **Modes**: `BIOS Mode`, `Host Mode`, `VM+Host Mode` (with custom **Profiles**, mode-filtered selector, and JSON Export/Import).
  - **Interactive Curve Editor**: Drag-and-drop SVG points, double-click or right-click to delete, hysteresis, and ramp-up/down smoothing.
  - **Sensor & Layout Customization**: Friendly aliases, hide/show sensors, collapsible cards, and sticky floating `Save Config` button.
  - **Connect to Server**: Guided multi-server switcher stored in the browser (`localStorage`) with a selectable default server and live `Connected to <host>` indicator.
- **Security & Access Control**:
  - Multi-user Web UI login with `admin` (full control) and `user` (read-only Monitor) roles.
  - Default initial login: **`admin` / `admin`** (change via the user button in the header or `Config → Security & Agent Token`).
  - Optional **Guest Mode** for login-free read-only Monitor access.
  - Password hashing with random salt (iterated SHA-256) and `HttpOnly`, `SameSite=Lax` session cookies.
  - Toggleable **Agent Bearer Token** (`no_auth`), plus one-click `Copy Installer` that automatically includes the server URL, VM name, and active token (or omits it when disabled).
- **Built-in OTA Updater**: Check and update **Server** and connected **Agents** from `About → Updates` using either the **Stable** or **Dev** channel (cached with rate-limit-free GitHub fallbacks).

---

## Quick Installation

### Proxmox / Linux Server (`pfc-server`)

- **Stable release** (default):
  ```bash
  curl -fsSL https://raw.githubusercontent.com/dasehe/PFC/main/scripts/install-server.sh | bash
  ```
- **Dev pre-release**:
  ```bash
  curl -fsSL https://raw.githubusercontent.com/dasehe/PFC/main/scripts/install-server.sh | bash -s -- --channel dev
  ```
- **Uninstall** (preserves `/etc/pfc`):
  ```bash
  curl -fsSL https://raw.githubusercontent.com/dasehe/PFC/main/scripts/install-server.sh | bash -s -- --uninstall
  ```

After installation, open `http://<PROXMOX_IP>:9876` and sign in with **`admin` / `admin`**. Change the default password from the user button in the top bar.

### Linking a VM Agent (`pfc-agent`)

The easiest method is to sign into the Web UI, open **`Config → VM Management`**, pick the OS, optionally enter the VM name, and click **`Copy Installer`** — it automatically fills in the server URL and active token (or omits the token if disabled in `Security & Agent Token`).

Manual commands:

- **Linux VM**:
  ```bash
  curl -fsSL https://raw.githubusercontent.com/dasehe/PFC/main/scripts/install-agent.sh | bash -s -- \
    --server http://<PROXMOX_IP>:9876 --vm <VM_NAME> [--token <TOKEN>] [--channel stable|dev]
  ```
- **Windows VM (PowerShell as Administrator)**:
  ```powershell
  irm https://raw.githubusercontent.com/dasehe/PFC/main/scripts/install-agent.ps1 -OutFile $env:TEMP\pfc-install.ps1
  & $env:TEMP\pfc-install.ps1 -ServerUrl "http://<PROXMOX_IP>:9876" -VmName "<VM_NAME>" -Token "<TOKEN>"
  ```
  Pass `-NoAuth` instead of `-Token` if agent tokens are disabled on the server.

---

## Documentation

- [Architecture & Protocol](docs/ARCHITECTURE.md)
- [Hardware & OS Compatibility](docs/HARDWARE_COMPATIBILITY.md)
- [Installer Design](docs/INSTALLER_DESIGN.md)
- [Project Roadmap](docs/ROADMAP.md)

---

## Building from Source

Requires Go 1.22+.

```bash
go test -v ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o pfc-server ./cmd/pfc-server
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o pfc-agent ./cmd/pfc-agent
```

---

## Repository Structure

```text
pfc/
├── cmd/
│   ├── pfc-server/        # Proxmox/Linux daemon + embedded Web UI
│   └── pfc-agent/         # Multi-OS VM telemetry agent (Windows/Linux)
├── internal/
│   ├── api/               # REST API, RBAC, session auth, OTA endpoints
│   ├── config/            # Atomic JSON config, password hashing, user roles
│   ├── engine/            # Curves, hysteresis, ramp limiting, calibration, fail-safe
│   ├── hwmon/             # Linux sysfs hwmon discovery & PWM control
│   ├── telemetry/         # Guest sensor & GPU collectors (Windows/Linux)
│   └── updater/           # Dev/Stable self-updater with rate-limit-free fallback
├── web/                   # Embedded FanControl-style Web UI
├── scripts/               # One-line installers (server, Linux agent, Windows agent)
└── docs/                  # Architecture, compatibility, and roadmap
```

---

## License

Copyright (C) 2026 dasehe. PFC is free software under the [GNU Affero General Public License v3 or later](LICENSE): use it, study it, change it and share it.
Whoever distributes it, or offers a modified version over a network, must publish the source under the same licence. See [NOTICE](NOTICE).
