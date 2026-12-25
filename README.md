# PFC — Proxmox Fan Control

**PFC** is a lightweight, hardware-agnostic fan and thermal management system for **Proxmox VE** (and Linux hosts) with optional multi-OS VM telemetry agents (**Windows** and **Linux**) and an embedded **FanControl-style Web UI**.

The host runs autonomously at all times. When a VM is active and configured to report telemetry (such as passthrough GPU temperatures), Proxmox ingests those metrics over the internal bridge network with an automatic TTL watchdog. If the VM is powered off or disconnects, Proxmox seamlessly falls back to host-only sensors.

---

## Key Features

- **Hardware-Agnostic (`hwmon`)**: Auto-discovers `/sys/class/hwmon/*` controllers and sensors by stable `(driver, device_path)` across motherboards (`nct6775`/`nct6798`, `it87`, `dell_smm`, `k10temp`, `coretemp`, `nvme`, `nouveau`, `amdgpu`).
- **Host-Autonomous**: Runs as a native `systemd` service and needs no other fan software. Do not run CoolerControl, `fancontrol`, `fan2go` or `thinkfan` next to it: two controllers fight for the same PWM (PFC warns when it sees one).
- **Fail-Safe**: see [Safety behaviour](#safety-behaviour).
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
  - Lockout after repeated failed sign-ins; driver installation is refused while `admin` / `admin` still works.
  - Updates and installers only accept binaries from this repository's releases and verify them against `checksums.txt` (this detects corruption or a redirected download, not a compromised repository).
  - Traffic is plain HTTP: keep the port on a trusted LAN or behind a TLS reverse proxy.
  - Default initial login: **`admin` / `admin`** (change via the user button in the header or `Config → Security & Agent Token`).
  - Optional **Guest Mode** for login-free read-only Monitor access.
  - Password hashing with random salt (iterated SHA-256) and `HttpOnly`, `SameSite=Lax` session cookies.
  - Toggleable **Agent Bearer Token** (`no_auth`), plus one-click `Copy Installer` that automatically includes the server URL, VM name, and active token (or omits it when disabled).
- **Built-in OTA Updater**: Check and update **Server** and connected **Agents** from `About → Updates` using either the **Stable** or **Dev** channel (cached with rate-limit-free GitHub fallbacks).

---

## Modes

| Mode | Who drives the fans | Sensors used |
|---|---|---|
| **BIOS** | The motherboard. PFC writes nothing, settings are locked | - |
| **Host** | PFC | Host only; guest GPUs stay with their driver |
| **VM+Host** | PFC | Host and guest (for example a passthrough GPU) |

## Supported systems

The binaries are static, so they do not depend on the distribution's libraries. The installers handle `apt`, `dnf`, `zypper`, `pacman` and `apk`, with `systemd` or OpenRC.

| Tested (install, driver build, restart, agent, removal) | Kernel |
|---|---|
| Rocky 9 | 5.14 |
| Ubuntu 22.04 / 24.04 | 5.15 / 6.8 |
| Debian 12 / 13 | 6.1 / 6.12 |
| Alpine 3.23 (OpenRC) | 6.18 |
| Fedora 45, openSUSE Tumbleweed, Arch | 7.2 - 7.3 |
| Proxmox VE 9, on real fan hardware | 6.14, 6.17, 7.0, 7.3 |

- Rolling distributions (Arch, Alpine, Tumbleweed) only offer headers for their newest kernel: update and reboot before installing if the `it87` driver is needed.
- The distributions above were tested in virtual machines, which have no fan chip: there the driver is compiled but drives nothing.
- Not supported: immutable systems where packages cannot be installed (only the kernel's own drivers work), BSD and macOS. ARM64 is built but not tested. Guests on Windows are only tested on Windows 11.

## First run

1. Install the server (below). It installs `lm-sensors`, loads the kernel driver your board needs and, for ITE chips the kernel lacks, builds `it87` with DKMS. Fans stay with the BIOS.
2. Kernel updates are covered: headers that follow each installed kernel series are kept, and before starting the service rebuilds `it87` if the running kernel lacks it.
3. Open the web UI, change the default password and press **Detect & calibrate my fans**.
4. PFC finds every connected fan and pump, measures the duty-to-RPM table of each one, creates quiet curves and Host / VM+Host profiles.

Calibration records the real stop and start duty, minimum and maximum RPM, the saturation point, fans that never stop, stepped fans and noisy tachometers, and re-measures two extra points as a self-test. It takes a few minutes per fan.

**AIO pumps** are never taken below 30 % (default minimum 35 %), their stop point is never probed and 0 RPM forces full speed. A header the BIOS runs flat out at high RPM is assumed to be a pump; change the type on the fan card if that is wrong.

## Safety behaviour

| Situation | What PFC does |
|---|---|
| Temperature reaches the critical value (Host and VM+Host) | All driven fans to 100 %, calibration aborted; released 3 °C below |
| A curve has no live sensor (VM off, sensor gone, no curve) | Fan returns to its original BIOS mode; full speed if that mode was a fixed duty |
| A fan with tachometer reads 0 RPM while driven | Kick-start retries, then 100 % and an error on the card |
| Server stops, or a fan is removed or disabled | The original `pwm*_enable` mode is restored |
| Server crashes, is killed or hangs | `systemd` runs `pfc-server -restore`; the watchdog restarts a hung loop (`systemd`; OpenRC restores and respawns but has no watchdog) |
| A VM agent loses the server or exits (Linux) | GPU fans return to driver control |

The crash and hang protection lives in the systemd unit: installations upgraded from an older version must run `install-server.sh` again (and reboot once, so the BIOS fan modes the old version overwrote come back).

A killed Windows agent releases the GPU fan when it starts again. A GPU at 88 °C (hotspot 103 °C) is handed back to its driver, and the AMD manual curve always reaches 100 % at 90 °C.

### GPU fan control inside a VM

| GPU / guest | Temperature | Fan control |
|---|---|---|
| NVIDIA on Windows | yes | yes (NVML, minimum 30 %) |
| AMD RDNA on Windows | yes | yes, with nobody signed in (Overdrive8, 20-100 %; tested on RX 7600 XT) |
| AMD RDNA3 on Linux | yes | yes, kernel 6.7+; the installer enables the overdrive feature, reboot once. Below about 50 °C the card keeps its fan stopped unless the kernel is 6.13+ (that part is untested) |
| Older AMD / nouveau on Linux | yes | where the guest exposes a writable `pwm` |
| NVIDIA proprietary on Linux | yes | yes (NVML through `python3`, minimum 30 %) |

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
