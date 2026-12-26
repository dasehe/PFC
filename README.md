# PFC — Precision Fan Control

*Precision cooling for any platform.*

**PFC** is a lightweight, hardware-agnostic fan and thermal management system for **Linux servers**, at home on **Proxmox VE**, with optional multi-OS VM telemetry agents (**Windows** and **Linux**) and an embedded **FanControl-style Web UI**.

The host runs autonomously at all times. When a VM is active and configured to report telemetry (such as passthrough GPU temperatures), Proxmox ingests those metrics over the internal bridge network with an automatic TTL watchdog. If the VM is powered off or disconnects, Proxmox seamlessly falls back to host-only sensors.

---

## What it does

- **Two modes.** *BIOS*: the motherboard controls every fan and PFC writes nothing. *Automatic*: PFC drives the fans from every sensor it has, on the host and in virtual machines (for example a passthrough GPU).
- **One behaviour to choose**: Quiet, Balanced, Performance, or Custom for your own curves.
- **Sets itself up**: installs drivers, finds fans and AIO pumps, measures the real duty-to-RPM table of each one and creates the curves.
- **Fails safe**: emergency cooling, BIOS modes restored on exit or crash, pumps never stopped.
- **Guests**: a small agent for Windows and Linux reports temperatures and controls NVIDIA and AMD GPU fans.
- **All-in-one setup**: runs on a new installation and from the web interface; installs what is missing, detects and measures every fan and pump and adapts the behaviours to the machine. Each behaviour can be calibrated again on its own.
- **Operations**: history charts, ntfy and webhook notifications, HTTPS, users, API tokens, self update.

It needs no other fan software. Do not run CoolerControl, `fancontrol`, `fan2go` or `thinkfan` next to it.

---

## Quick Installation

### Proxmox / Linux Server (`pfc-server`)

- **Stable release** (default):
  ```bash
  curl -fsSL https://github.com/dasehe/PFC/releases/latest/download/install-server.sh | bash
  ```
- **Dev pre-release**:
  ```bash
  curl -fsSL https://github.com/dasehe/PFC/releases/latest/download/install-server.sh | bash -s -- --channel dev
  ```
- **Uninstall** (preserves `/etc/pfc`):
  ```bash
  curl -fsSL https://github.com/dasehe/PFC/releases/latest/download/install-server.sh | bash -s -- --uninstall
  ```

After installation, open `http://<PROXMOX_IP>:9876` and sign in with **`admin` / `admin`**. Change the default password from the user button in the top bar.

### Linking a VM Agent (`pfc-agent`)

The easiest method is to sign into the Web UI, open **`Config → VM Management`**, pick the OS, optionally enter the VM name, and click **`Copy Installer`** — it automatically fills in the server URL and active token (or omits the token if disabled in `Security & Agent Token`).

Manual commands:

- **Linux VM**:
  ```bash
  curl -fsSL https://github.com/dasehe/PFC/releases/latest/download/install-agent.sh | bash -s -- \
    --server http://<PROXMOX_IP>:9876 --vm <VM_NAME> [--token <TOKEN>] [--channel stable|dev]
  ```
- **Windows VM (PowerShell as Administrator)**:
  ```powershell
  irm https://github.com/dasehe/PFC/releases/latest/download/install-agent.ps1 -OutFile $env:TEMP\pfc-install.ps1
  & $env:TEMP\pfc-install.ps1 -ServerUrl "http://<PROXMOX_IP>:9876" -VmName "<VM_NAME>" -Token "<TOKEN>"
  ```
  Pass `-NoAuth` instead of `-Token` if agent tokens are disabled on the server.

---

### Removing

```bash
curl -fsSL .../install-server.sh | bash -s -- --purge      # server, config and the drivers it installed
curl -fsSL .../install-agent.sh  | bash -s -- --uninstall  # Linux guest
```
```powershell
& $env:TEMP\pfc-install.ps1 -Uninstall                    # Windows guest
```

All installers accept a local mirror of a release (`--base-url` / `-BaseUrl`) holding the binaries and `checksums.txt`.

---

## Notifications, history and integration

- **Config -> Notifications**: ntfy or webhook warnings for stopped fans or pumps, emergency cooling, missing sensors and silent VMs.
- **History**: temperatures and fan speeds for the last hour up to seven days.
- **Other panels**: [integration API](docs/INTEGRATION.md) with read only tokens and an embeddable view.
- The token agents use only sends telemetry. Scripts need an API token.

## Documentation

- [Architecture & Protocol](docs/ARCHITECTURE.md)
- [Hardware & OS Compatibility](docs/HARDWARE_COMPATIBILITY.md)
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
