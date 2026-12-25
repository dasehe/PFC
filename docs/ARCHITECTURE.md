# Architecture

## Goals

1. Cooling never depends on a running virtual machine: the host owns the hardware and the safety rules.
2. Works with whatever `hwmon` chip the board has; installs what is missing.
3. One static Go binary for the server, one for the agent; the web interface is embedded.

## Parts

| Package | Role |
|---|---|
| `internal/hwmon` | Sysfs sensors and PWM; remembers each channel's BIOS mode and restores it |
| `internal/engine` | One tick per second: sensors, curves, safety, calibration, setup wizard |
| `internal/calib` | Measures the duty-to-RPM table of a fan or pump |
| `internal/config` | JSON configuration, validation, migration, backups |
| `internal/api` | HTTP API, sessions, tokens |
| `internal/alerts`, `internal/history` | Notifications and charts |
| `internal/autosetup` | Drivers and packages per distribution |
| `internal/telemetry` | What the agent reads and controls inside a guest |
| `internal/pve` | Which guests Proxmox says are running |
| `web/` | Plain HTML, CSS and JavaScript, no build step |

## Control rules, in order

1. **BIOS mode**: restore and write nothing.
2. A sensor at or above the critical temperature: every fan at 100 %.
3. Otherwise the fan's curve (hottest or average of its sources, smoothed over the response time, with hysteresis and ramps) or its fixed speed.
4. No live sensor: give the fan back to the BIOS, or full speed if the BIOS mode is a fixed duty.
5. Spin guard: stop floor, kick start, stalled fan detection; pumps have a hard floor.

The server restores the BIOS modes on exit; `systemd` runs `pfc-server -restore` after a crash and restarts a hung loop.

## Guests

The agent posts temperatures to `POST /api/v1/telemetry` every few seconds with a time to live and receives GPU fan directives. If the server stops answering, or the control disappears, it hands the fan back to the driver.

The stable API for other programs is in [INTEGRATION.md](INTEGRATION.md).
