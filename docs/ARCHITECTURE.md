# Architecture

## Goals

1. Cooling never depends on a running virtual machine: the host owns the hardware and the safety rules.
2. Works with whatever `hwmon` chip the board has; installs what is missing.
3. One static Go binary for the server, one for the agent; the web interface is embedded.

## Parts

| Package | Role |
|---|---|
| `internal/hwmon` | Sysfs sensors and PWM; remembers each channel's BIOS mode and restores it |
| `internal/engine` | One tick per second: sensors, curves, safety; setup wizard, behaviours, load test, learning |
| `internal/calib` | Measures the duty-to-RPM table of a fan or pump |
| `internal/sessions` | Recordings of real use: storage, report, judgement per game, proposals |
| `internal/history` | Chart data: every second for 30 minutes, then every 10 s and every 5 minutes |
| `internal/alerts` | Notifications |
| `internal/config` | JSON configuration, validation, migration, backups |
| `internal/api` | HTTP API, sessions, tokens |
| `internal/autosetup` | Drivers and packages per distribution; rebuilds drivers after a kernel change |
| `internal/telemetry` | What the agent reads and controls inside a guest |
| `internal/pve` | Which guests Proxmox says are running |
| `internal/tlsutil`, `internal/updater` | Certificates and self update |
| `web/` | Plain HTML, CSS and JavaScript, no build step |

## Fan kinds

`fan`, `cpu` (the processor's cooler) and `pump`. `cpu` and `pump` are never driven below 30 %, not even while calibrating, and 0 RPM sends them to 100 %. Their power is raw; an ordinary fan's 0-100 % is rescaled to its measured useful range.

## Curves and behaviours

Quiet, Balanced and Performance each have read only curves (one for fans, one for pumps, one per host GPU driver), generated with a first point set from the machine's resting temperature. Custom uses the user's curves.

## Control rules, in order

1. **BIOS mode**: restore and write nothing.
2. A sensor at or above the critical temperature: every fan at 100 %. GPU hotspot, junction and memory sensors count 15 °C lower.
3. **Find it**: the chosen fan at full power, the others quiet (pumps and CPU coolers keep turning; on a warm machine nothing is stopped).
4. A **load test**, **Thermal Impact Analysis** or a **learning** session sets the power of its fans; learning gives way to 100 % near the critical temperature.
5. Otherwise the fan's curve (hottest or average of its sources, smoothed over the response time, with hysteresis and ramps) or its fixed speed.
6. No live sensor: give the fan back to the BIOS, or full speed if the BIOS mode is a fixed duty.
7. Spin guard: floor above the measured stop point, kick start, a higher floor after a stall, stalled fan detection; never below 35 % for a fan never measured.

The server restores the BIOS modes on exit; `systemd` runs `pfc-server -restore` after a crash and restarts a hung loop. Tachometer readings far above anything measured for a fan are dropped.

## Learning from sessions

A session stores temperatures (processor, each guest GPU and their hottest), GPU hotspots, processor and card load, card power and every fan's power and speed every 2 s, up to 6 h, in `/var/lib/pfc/sessions/`. With learning on, after 3 minutes the fans are held at 45, 80, 60 and 95 % in 3 minute steps. One minute averages under load are fitted to *temperature = a + b · power*; the proposal for a goal (80, 72 or 65 °C) is the power that line needs. Without enough variation in power nothing is predicted.

## Guests

The agent posts temperatures to `POST /api/v1/telemetry` every few seconds with a time to live and receives GPU fan directives. If the server stops answering, or the control disappears, it hands the fan back to the driver.

The stable API for other programs is in [INTEGRATION.md](INTEGRATION.md).
