# PFC — Precision Fan Control

*Precision cooling for everyone.*

**PFC** controls the fans and pumps of **Linux servers**, at home on **Proxmox VE**, from one static binary with an embedded web interface. Optional agents in virtual machines (**Windows** and **Linux**) add their temperatures, for example from a passthrough graphics card.

The host runs on its own at all times. While a virtual machine reports, its temperatures count; when it stops or disconnects, PFC carries on with the host's sensors.

---

## What it does

### Sets itself up
- The **All-in-one setup** installs the drivers it needs, finds every fan and pump, measures them and creates the profiles; a new installation starts there.
- Run it again at any time. It first asks whether there is liquid cooling and what each connector cools (**Spin** runs one so you can find it).
- Calibration measures how each fan really behaves: stop and start points, useful range, fixed steps, and how long slow controllers take to react.

### Controls
- **Two modes.** *BIOS*: the motherboard controls every fan and PFC writes nothing. *Automatic*: PFC drives them from host and virtual machine temperatures.
- **Profiles**: Quiet, Balanced and Performance are made by the first setup and stay as they are; duplicate one to make your own.
- **AutoTune** finds the slowest fan speeds that still cool and offers them as a new profile.
- **Your profiles**: fans in groups, each with a curve or a fixed speed; one per use or per game.
- Virtual machine graphics cards can be left to their driver, held at a speed or given their own curve.
- A sudden rise in temperature is answered at once, however calm the curve.
- **Curves** follow the hottest or the average of the sensors chosen; **Advanced** shows sensors, response, fan limits and the curves view.
- **Find it** runs one fan at full speed for a few seconds to locate it in the case.
- **Thermal Impact Analysis** measures how much each fan actually contributes to cooling under load, so speed is spent only where it lowers temperatures.

### Learns from real use
- **Sessions**: record a game or a program and get a report: peaks, time over your goal, what each fan did, and each card's hotspot, flagged when it looks like a cooling problem.
- Say whether you want it **quieter, balanced or coolest** and apply a curve for that game in one click. Several recordings of the same game are judged together.
- While recording, everything that affects the cooling is locked, and the agents' processor, graphics card and power readings are stored with it.
- Optionally PFC **tries several fan speeds while you play**, to learn how your temperatures respond and predict the result.
- Compare two recordings, or see **what another curve would have done** over one.

### Stays safe
- Emergency temperature: every fan at 100 %.
- Pumps and CPU coolers are never stopped; a fan that stalls is restarted and then kept a little higher.
- The motherboard gets the fans back on exit, stop or crash.

### Operates
- Temperature cards you choose, live fan charts and history from one minute to seven days.
- Overview as cards or curves, laid out your way: columns, compact size and order.
- **Dust blow-out**: bursts of full speed that loosen dust while the case fans push it out.
- **Case airflow**: place each fan in a drawing of the case and see an estimate of the pressure.
- ntfy and webhook alerts, HTTPS, users and read only viewers, API tokens, backup and restore, factory reset, self update (stable or preview).

It needs no other fan software. Do not run CoolerControl, `fancontrol`, `fan2go` or `thinkfan` next to it.

The interface is in English.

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

After installation, open `http://<PROXMOX_IP>:9876` and sign in with **`admin` / `admin`**. Change the default password from the user button in the top bar; until then, drivers can only be installed by the installer, not from the web interface.

On a new installation (or after a factory reset) the panel only offers the **All-in-one setup**: say whether there is liquid cooling and what each connector cools, and it measures every fan (a few minutes each). Until it completes, the motherboard keeps the fans. Restoring a backup is the other way in.

### Linking a VM Agent (`pfc-agent`)

Open **Settings -> Virtual machines**, type the VM name as in Proxmox, pick the OS and press **Get install command**: it carries the server address and a token that only works for that machine.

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
curl -fsSL .../install-server.sh | bash -s -- --purge      # server, config, history, recordings and the drivers it installed
curl -fsSL .../install-agent.sh  | bash -s -- --uninstall  # Linux guest
```
```powershell
& $env:TEMP\pfc-install.ps1 -Uninstall                    # Windows guest
```

All installers accept a local mirror of a release (`--base-url` / `-BaseUrl`) holding the binaries and `checksums.txt`.

---

## Notifications and integration

- **Settings -> Notifications**: ntfy or webhook warnings for stopped fans or pumps, emergency cooling, missing sensors and silent VMs.
- **Other panels**: [integration API](docs/INTEGRATION.md) with read only tokens and an embeddable view.
- The token agents use only sends telemetry. Scripts need an API token.

## Documentation

- [Architecture & Protocol](docs/ARCHITECTURE.md)
- [Hardware & OS Compatibility](docs/HARDWARE_COMPATIBILITY.md)
- [Project Roadmap](docs/ROADMAP.md)

---

## Building from Source

Requires Go 1.24+.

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
│   ├── pfc-server/   # Host daemon with the embedded web interface
│   └── pfc-agent/    # Guest agent (Windows, Linux)
├── internal/         # See docs/ARCHITECTURE.md
├── web/              # Web interface: plain HTML, CSS and JavaScript
├── scripts/          # Installers (server, Linux agent, Windows agent)
└── docs/             # Architecture, integration, compatibility, roadmap
```

---

## License

Copyright (C) 2026 dasehe. PFC is free software under the [GNU Affero General Public License v3 or later](LICENSE): use it, study it, change it and share it.
Whoever distributes it, or offers a modified version over a network, must publish the source under the same licence. See [NOTICE](NOTICE).
