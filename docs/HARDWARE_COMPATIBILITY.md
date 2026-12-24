# Hardware & OS Compatibility

## 1. Proxmox / Linux Host (`pfc-server`)

PFC relies on the Linux kernel's standard `hwmon` subsystem (`/sys/class/hwmon/`), making it compatible with a wide range of hardware without proprietary drivers.

### Common Supported Chips & Drivers
| Hardware Type | Typical Kernel Driver | Notes |
|---|---|---|
| AMD Ryzen CPUs | `k10temp`, `zenpower` | Package (`Tctl`/`Tdie`) and CCD temperatures |
| Intel Core / Xeon CPUs | `coretemp` | Package and per-core temperatures |
| ASUS / ASRock / MSI Super I/O | `nct6775`, `nct6798` | Multiple PWM channels (`pwm1..N`), `SYSTIN`, `CPUTIN` |
| Gigabyte Super I/O | `it87` | Newer B550/X570 boards (e.g., IT8688E) may require `it87-dkms` or `acpi_enforce_resources=lax` |
| Dell OptiPlex / Precision / PowerEdge | `dell_smm_hwmon` | Exposes `fan*` and `pwm*`; some BIOSes require EC unlock or `pwm1_enable=1` verification |
| NVMe SSDs | `nvme` | Composite and controller temperatures |
| Enterprise Servers (future) | `ipmitool` / IPMI | Optional backend for BMC-controlled server fans |

### Motherboard Quirks & Safety
- **Volatile `hwmon` numbering**: Linux assigns `hwmon0`, `hwmon1`, etc., in probe order, which can change between boots. PFC identifies devices by `(driver_name, sysfs_device_path)` rather than index.
- **Unwritable / BIOS-locked PWM**: Some OEM boards reject `pwm*_enable = 1` or revert it via the Embedded Controller (EC). PFC verifies writes and surfaces clear status warnings in the UI if a channel is read-only or overridden by BIOS.
- **Minimum PWM floor**: Configurable per channel (e.g., `20%` or `35%` for AIO pumps) so fans/pumps never stall accidentally.

---

## 2. Virtual Machines (`pfc-agent`)

The agent is designed to be OS-agnostic, using the same configuration format and HTTP/JSON telemetry protocol across guests:

### Windows Guests
- **Supported Versions**: Windows 10 / 11 (x64).
- **Sensor Sources**:
  - GPU temperatures (AMD/NVIDIA/Intel passthrough GPUs) via WMI / vendor APIs / LibreHardwareMonitor integration.
  - Guest CPU load / active foreground profile triggers (optional).
- **Deployment**: Single `pfc-agent.exe` binary running as a Windows Service (or Scheduled Task), plus optional lightweight system tray toggle.

### Linux Guests
- **Supported Distributions**: Debian, Ubuntu, Fedora, Arch, Alpine (x64 / ARM64).
- **Sensor Sources**:
  - `/sys/class/hwmon/*` (`amdgpu`, `nouveau`, `nvme`, etc.)
  - Optional `nvidia-smi` / `rocm-smi` fallback.
- **Deployment**: Single `pfc-agent` binary managed via `systemd`.

---

## 3. Tested Configurations

| Platform | Hardware / Sensors | Guest VM / GPU | Notes |
|---|---|---|---|
| Proxmox VE (ASUS B550) | Ryzen `k10temp` + Nuvoton `nct6798` (5 PWM channels) | Windows 11 + AMD Radeon RX 7600 XT | Curves, Manual, Identify, and Auto-Calibrate verified (`start_pwm` / `stop_pwm`); RDNA3 SMU clamps idle GPU fan at 20% |
| Proxmox VE (Gigabyte B550) | Ryzen `k10temp` + `gigabyte_wmi` | Windows 11 + NVIDIA RTX 3060 | Server & silent Windows agent verified; PWM channels require `it87-dkms` for IT8688E |
| Proxmox VE (Dell OptiPlex 7060) | Intel `coretemp` + `dell_smm` + `nouveau` (Quadro K600) | Zorin OS 18 (Linux, VirGL) | Both `dell_smm` and `nouveau` PWM writes verified; `dell_smm` reports empty `pwm1` while in BIOS mode (`pwm1_enable=2`); Linux agent auto-link tested with and without token |
