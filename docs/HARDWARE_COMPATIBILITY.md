# Hardware & OS Compatibility

## 1. Proxmox / Linux Host (`pfc-server`)

PFC relies on the Linux kernel's standard `hwmon` subsystem (`/sys/class/hwmon/`), making it compatible with a wide range of hardware without proprietary drivers.

### Common Supported Chips & Drivers
| Hardware Type | Typical Kernel Driver | Notes |
|---|---|---|
| AMD Ryzen CPUs | `k10temp`, `zenpower` | Package (`Tctl`/`Tdie`) and CCD temperatures |
| Intel Core / Xeon CPUs | `coretemp` | Package and per-core temperatures |
| ASUS / ASRock / MSI Super I/O | `nct6775`, `nct6798` | Multiple PWM channels (`pwm1..N`), `SYSTIN`, `CPUTIN` |
| Gigabyte and other ITE Super I/O | `it87` | PFC builds the maintained out-of-tree driver when the kernel's one does not know the chip, and rebuilds it after a kernel change |
| Dell OptiPlex / Precision / PowerEdge | `dell_smm_hwmon` | Few fixed speeds; some controllers take about 11 s to react, which calibration measures and waits for. Some BIOSes override manual control |
| NVMe SSDs | `nvme` | Composite and controller temperatures |
| Enterprise Servers (future) | `ipmitool` / IPMI | Optional backend for BMC-controlled server fans |

### Motherboard Quirks & Safety
- **Volatile `hwmon` numbering**: Linux assigns `hwmon0`, `hwmon1`, etc., in probe order, which can change between boots. PFC identifies devices by `(driver_name, sysfs_device_path)` rather than index.
- **Unwritable / BIOS-locked PWM**: Some OEM boards reject `pwm*_enable = 1` or revert it via the Embedded Controller (EC). PFC verifies writes and surfaces clear status warnings in the UI if a channel is read-only or overridden by BIOS.
- **Stalls and pumps**: calibration finds where each fan stops; pumps and CPU coolers are never taken below 30 %. Mark an AIO pump as such: no board reliably says which connector it is on.
- **Shared headers**: a header wired as a copy of another (some `CPU_OPT`) cannot be controlled apart.

---

## 2. Virtual Machines (`pfc-agent`)

The agent is designed to be OS-agnostic, using the same configuration format and HTTP/JSON telemetry protocol across guests:

### Windows Guests
- Windows 10 / 11 (x64); runs from a scheduled task.
- AMD through the driver's library (temperatures, hotspot, fan control with Overdrive8), NVIDIA through NVML and `nvidia-smi` (temperature, fan control), other sensors through LibreHardwareMonitor or OpenHardwareMonitor if running.

### Linux Guests
- systemd or OpenRC distributions (x64, ARM64).
- `/sys/class/hwmon` (`amdgpu`, `nouveau`, `nvme`, ...) and `nvidia-smi`; NVIDIA fans through NVML (needs Python 3 in the guest).
- A guest without a passthrough card (virtual GPU) has no sensors to report.

---

## 3. Tested Configurations

| Platform | Hardware / Sensors | Guest / GPU | Verified |
|---|---|---|---|
| Proxmox VE, ASUS B550 | Ryzen 7 5800X `k10temp`, Nuvoton `nct6798` (4 fans and AIO pump) | Windows 11, Radeon RX 7600 XT | Setup, calibration, behaviours, load test, sessions with learning; GPU temperature and hotspot |
| Proxmox VE, Gigabyte B550 Gaming X V2 | Ryzen 7 3800X `k10temp`, ITE `it8689` (3 fans and AIO pump) | Windows 11, GeForce RTX 3060 | Setup and calibration, driver build across kernels 6.14 to 7.x, agent |
| Proxmox VE, Dell OptiPlex 7060 | Intel `coretemp`, `dell_smm`, `nouveau` (Quadro K600) | Linux with virtual GPU | `dell_smm` and `nouveau` control; Linux agent |

Installation is checked in CI on Debian, Ubuntu, Fedora, Rocky, Arch, openSUSE Tumbleweed and Alpine.
