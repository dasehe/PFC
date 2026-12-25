# Changelog

## 0.14.0

### Safety
- Fans never drop to minimum without a live sensor; the stop floor applies after range scaling; calibration aborts on heat.
- The original BIOS fan mode is remembered and restored, also after a crash; BIOS mode writes nothing.
- AIO pumps are never stopped and run at full speed if they report 0 RPM.

### Security
- **Breaking:** the agent token no longer works as an administrator token. Create an API token for scripts.
- Per-VM agent tokens, optional HTTPS with certificate pinning on agents, login lockout, stored XSS fixed.
- Updates and installers only accept release binaries that match their checksums.

### Features
- Self-contained setup: packages and kernel drivers are installed for you; `it87` is rebuilt after kernel updates.
- One-click detection and measured calibration; Quiet, Balanced and Performance behaviours.
- Curve response time against temperature spikes.
- Notifications (ntfy, webhook) and history charts.
- GPU fan control for NVIDIA and AMD guests on Windows and Linux.
- Integration API for other panels (see docs/INTEGRATION.md).
- apt, dnf, zypper, pacman and apk; systemd and OpenRC.

After upgrading an older installation, run `install-server.sh` again and reboot once.
