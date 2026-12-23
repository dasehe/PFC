# One-Line Installer Design

A core goal of **PFC** is effortless deployment directly from GitHub (`dasehe/pfc`) using a single command on both Linux/Proxmox hosts and Windows/Linux VMs.

---

## 1. Proxmox / Linux Server (`install-server.sh`)

```bash
curl -fsSL https://raw.githubusercontent.com/dasehe/pfc/main/scripts/install-server.sh | bash
```

### Planned Behavior
1. Detect OS and architecture (`linux/amd64`, `linux/arm64`).
2. Download the latest `pfc-server` release binary from GitHub Releases (with SHA256 checksum verification) and install to `/usr/local/bin/pfc-server`.
3. Create `/etc/pfc/config.yaml` (only if it does not already exist):
   - Auto-generate a random API/agent Bearer token.
   - Bind to the host's local management/bridge interface on the configured port.
   - Default to safe `host` or `bios` mode until curves are configured.
4. Install and enable `/etc/systemd/system/pfc-server.service`.
5. Print the Web UI URL and generated agent token so the user can immediately open the UI and connect VMs.

### Supported Flags (Non-Interactive)
- `--port <port>` (default `9876`)
- `--bind <ip>` (default `0.0.0.0` or bridge IP)
- `--uninstall` (stops service, restores BIOS `pwm*_enable = 2`, removes binary)

---

## 2. Linux VM Agent (`install-agent.sh`)

```bash
curl -fsSL https://raw.githubusercontent.com/dasehe/pfc/main/scripts/install-agent.sh | bash -s -- --server http://<PROXMOX_IP>:9876 --token <TOKEN>
```

### Planned Behavior
1. Detect architecture (`amd64` / `arm64`) and download `pfc-agent`.
2. Write `/etc/pfc/agent.yaml` with server URL, token, and `enabled: true`.
3. Register and start `pfc-agent.service` via `systemd`.

---

## 3. Windows VM Agent (`install-agent.ps1`)

```powershell
irm https://raw.githubusercontent.com/dasehe/pfc/main/scripts/install-agent.ps1 | iex
```

### Planned Behavior
1. Check for Administrator privileges (self-elevate or prompt clearly if needed for service installation).
2. Download `pfc-agent.exe` from GitHub Releases (with SHA256 verification) to `C:\Program Files\PFC\pfc-agent.exe`.
3. Prompt (or accept environment variables/parameters) for:
   - Proxmox PFC Server URL (e.g., `http://192.168.1.100:9876`)
   - Agent Token
   - Friendly VM name
4. Write `C:\ProgramData\PFC\agent.yaml`.
5. Register `PFC Agent` as a Windows Service (`sc.exe` / native Go service wrapper) set to start automatically.
6. Provide an uninstall option (`-Uninstall`).
