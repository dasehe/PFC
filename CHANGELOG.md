# Changelog

## 0.29.0

Stable release with everything since 0.27.0.

- **A simpler interface**: Mode, Profile and AutoTune; everything else shows with the **Advanced** switch.
- **Quiet, Balanced and Performance are made by the setup and do not change.** Duplicate one to edit a copy; repeating the setup makes the three anew and keeps your own profiles.
- **AutoTune** finds the slowest fan speeds that still cool under load and offers them as a new profile.
- **A new or reset installation waits for the All-in-one setup**: until it completes (or a backup is restored) the motherboard keeps the fans. It no longer starts by itself.
- **Recordings** only watch unless told to try fan speeds. Stopping one asks three questions and previews each way of cooling; several recordings can be judged together.
- **Dust blow-out** (Advanced): bursts of full speed for the case fans, which then empty the case while the coolers have theirs.
- Curve points stay in order, give way to each other and can be inserted; graphics cards can sit among the fans; the Curves view has its settings; Settings is split into sections and charts keep the full width.

The separate curve editor is gone: curves are edited inside their profile. Curves made apart before stay in the configuration, unused ones unseen. Going back to 0.27.0 means restoring a configuration backup made before updating.

## 0.29.0-dev

- **Dust blow-out** (Advanced): the case fans get bursts of full speed first; then the exhaust fans keep running to empty the case while the processor cooler and radiator get theirs, ending with a flush. The pump takes no part.

## 0.28.1-dev

- **A new or reset installation waits for the All-in-one setup**: the panel offers only that (or restoring a backup) and the motherboard keeps the fans. The setup no longer starts by itself.
- AutoTune waits for the temperature to settle, checks a refused step against the old speed again so a drifting temperature is not blamed on the fans, and its curves reach full power near the emergency temperature instead of just above the load's.
- The processor load PFC generates (AutoTune, load tests) is now as hot as real heavy work.

## 0.28.0-dev

- **A simpler interface**: Mode, Profile and AutoTune; everything else shows with the **Advanced** switch.
- **Quiet, Balanced and Performance are made by the first setup and do not change.** Duplicate one to edit a copy; only repeating the whole setup makes them anew.
- **AutoTune** slows each group of fans step by step under load while that costs under 1 °C, and offers the result as a new profile.
- Curves are edited inside the profile that uses them: the separate curve editor, the loose curve list and the Behaviours page are gone. Curves made apart before stay in the configuration, unused ones unseen.

## 0.27.2-dev

- Curves view: every card has a folded **Settings** to change its curve or speed, sensors, response and each of its fans (graphics cards: their fan control).

## 0.27.1-dev

- Sessions: recording no longer changes the fans unless asked. Stopping it shows three questions (noise, temperature, reaction), answered in advance from what was measured, and a preview of each way of cooling; several recordings can be judged together.
- Curve points stay in order of temperature, the others give way when one is raised or lowered so the curve never goes down, and each row can insert a point after it.
- Charts take the full width again after being drawn off screen (a session stopped from the overview) or when the window changes.
- The overview keeps its size after visiting another tab, for example to record a session.
- With "No headings", graphics cards can be placed among the fans.
- Settings has its own section for Subprofiles, Behaviours, Curves, Hardware and Advanced, instead of one long page.
- Sensor lists fold, with what is chosen written on the fold.

## 0.27.0

Stable release with everything since 0.20.1.

- **Custom is made of subprofiles**: fans in groups, each with its own curve (automatic or chosen sensors, response and hysteresis) or a fixed speed. Start from suggested groups, a copy of what is in use, empty, or from a recorded game. Your earlier Custom setup becomes a subprofile when you update.
- **Overview**: Cards or Curves view, groups that fold, and **Edit Layout** (1 to 4 columns, compact cards, a grid to drop cards on, order by dragging or arrows).
- **Faster answer to sudden rises**, so a calm curve no longer ends in emergency cooling.
- **Virtual machine graphics cards**: their own curve, live charts, their place in the Curves view and in History; processor and card load and power are reported.
- **Sessions**: record a game or program, get a report and advice, compare recordings. While recording, nothing that affects the cooling can change.
- **Thermal Impact Analysis** measures what each fan really cools, and **Case airflow** estimates the pressure from where you put each fan in a drawing of the case.
- Fixes: stalling fans, wild tachometer readings, renamed fans in charts, agent updates, and power reading on cards such as the RX 7600 XT.

Settings is now split into Profiles and Advanced. Going back to 0.20.1 means restoring a configuration backup made before updating.

## 0.27.0-dev

- **Overview layout**: 1 to 4 columns, compact cards, groups stacked, side by side or without headings, and everything can be reordered by dragging or with arrows. Each browser keeps its own.

## 0.26.4-dev

- Virtual machine graphics cards now appear in the Curves view with their curve or fixed speed, have a live chart in the Cards view, and their fan is kept in History.

## 0.26.3-dev

- The sensor "Every virtual machine GPU" is now "Graphics card (whichever VM has it)", with an explanation, and a single machine's card is no longer offered twice.

## 0.26.2-dev

- Curves PFC makes by itself (suggested groups, game profiles, new groups) react faster.
- A sudden rise is no longer held back by a calm curve: after a few seconds the averaged temperature stays within 8 °C of the reading, and from 10 °C under the emergency temperature fans follow the reading and speed up at once.
- Virtual machine graphics cards can have their own curve, edited on their card.
- Subprofile groups with their own curve now have response time, hysteresis, speed up, slow down and how several sensors combine.

## 0.26.1-dev

- Overview as **Cards** or **Curves**: for each fan group, its curve with what it does now, and temperature and speed over time.

## 0.26.0-dev

- Overview: each fan group folds. Curves can be made and deleted in Settings, and a group can use one of them. Refreshing no longer scrolls lists back to the top.
- AMD agent: power is now read on cards that only report board power (RX 7600 XT).
- **Custom subprofiles with fan groups**: put the fans in groups (each fan in one group at most, the pump apart), and give each group a curve with automatic or chosen sensors, or a fixed speed. Start from suggested groups, from a copy of what is in use, empty, or from a recorded game. Earlier Custom setups and profiles are turned into subprofiles.
- **Simpler interface**: the curve of a fan is now set by its group; per fan limits are under Advanced; Settings is split into Profiles and Advanced (case airflow, Thermal Impact Analysis, unused connectors, emergency temperature).

## 0.25.0-dev

- **Case layout editor**: the fans PFC detected are put on a drawing of the case by clicking or dragging (front, top, rear, bottom, side panel or inside), with direction, fans per connector and radiator set there.

## 0.24.0-dev

- **Case airflow**: give each fan a position (front, bottom, side, top, rear), fans per connector and whether it blows through a radiator. PFC draws the case, estimates the pressure, simulates each choice (less dust, balanced flow, better thermal flow or leave it) and applies the one you pick.
- "Which fan helps?" is now **Thermal Impact Analysis**.
- **Cooling profiles** inside Custom: named setups where every fan and pump does its own thing. A recorded game gets one proposed (pump fixed, radiator following the processor, case fans following processor and card, quiet ones where Thermal Impact Analysis found no effect), shown fan by fan before saving. Pick them from the Overview; your hand made setup stays as "My own setup".

## 0.23.1-dev

- Proposals predict temperatures only from recordings where PFC tried fan speeds: with fans following a curve, heat drives the speed, not the other way round.

## 0.23.0-dev

- Agents report how busy the processor and the graphics card are and the card's power; the host measures its own processor. Shown on the card, in History and in session reports, and used to tell which minutes of a recording were under load.
- While a session is being recorded nothing that affects the cooling can be changed (behaviour, mode, settings, calibrations, tests, updates): the page says so and the server refuses it until you stop. A recording also knows the behaviour of each moment. Moments under BIOS or while PFC measures something are not used to learn.

## 0.22.0-dev

- **Which fan helps?** (Settings): under load, each fan in turn goes to full power and the change in every temperature is measured, so you know which ones are worth speeding up (`/api/v1/influence`).
- The first automatic setup no longer stops any fan, since nobody has said which one is the pump; ordinary fans keep 30 % as minimum until All-in-one measures them fully.
- An agent update is asked of each machine once: a newer agent installed later is no longer pulled back.
- Saving a change made while a behaviour is in use asks before replacing your saved Custom setup.

## 0.21.4-dev

- A device that disappears (a card passed to a virtual machine, a driver that stopped) says so, and a long message no longer widens the page on a phone.

## 0.21.3-dev

- A reading taken while a fan was still coasting below its stop point no longer stays in its measured curve.

## 0.21.2-dev

- When the fans were tried at several speeds and cooled nothing, the proposal keeps them low and says so (it used to claim they had not varied, and raise them).
- The speed changes made while learning are no longer reported as fans hunting.

## 0.21.1-dev

Fixes from a code review:

- Learning ignores pumps and hand set fans; recordings made under BIOS count as such; cards on the host are recorded; charts record a guest card's own temperature, not its hotspot.
- A game's advice can suggest a quieter behaviour, and no longer asks for Performance when it was already tried. A new game curve is modelled on one that reads processor and cards, and is not created without fans to follow it.
- Floors learned from stalls are kept across restarts. Renaming a fan renames it in recordings too. **What if** reads what the curve reads. Only the newest 100 recordings are kept.
- Factory reset waits for a load test; expired sign-ins are forgotten; agent update targets live next to the configuration; `--purge` also removes `/var/lib/pfc`; NVML is also looked for in NVSMI.

## 0.21.0-dev

- New **Sessions** tab: record a game or a program, get a report (peaks, time over your targets, fan power and swings), advice with the behaviour or a curve for it, and compare two recordings (`/api/v1/sessions`).
- Recordings with the same name are judged together: what each behaviour achieved, which suits the game best and a curve for it (`/api/v1/games`). **What if** draws what another curve would have done over a recording.
- Say what you want (quieter, balanced or coolest) and get a curve for the game in one click. Session reports show each card's hotspot and its gap over the GPU temperature, and flag it for checking when it runs wide or very hot. Optionally PFC tries several fan speeds while you play, to learn how your temperatures respond and predict the result.
- Renaming a fan no longer cuts its charts: its past readings follow the new name.
- Opening the settings of one fan no longer stretches the other cards into empty boxes.

## 0.20.2-dev

- A fan that stalls while driven (seen: kicked and stalling again every 40 s) is kept higher from then on, and the margin above the measured stop point grows from 2 to 5 points.
- Wild tachometer readings (13 000 RPM on a 1 300 RPM fan) are no longer shown or recorded.

## 0.20.1

Stable release with everything since 0.17.9.

- Quiet, Balanced and Performance have their **own curves**, made by the setup and read only; Custom has yours.
- **All-in-one asks** whether there is liquid cooling and what each connector cools, with **Spin** to find it. The pump and the CPU fan are never stopped, and one that stalls above 30 % is kept above that point.
- New fan type **CPU cooler**. Case fans are called "Chassis".
- **Find it** on each fan card runs it at full speed; it is locked while something is being measured.
- The curve editor shows the temperature the curve reads now, and **Auto-tune with CPU load** proposes its points.
- Fixes: fans never calibrated are no longer driven where they could stand still, one wrong reading no longer repeats a whole calibration, and saving an old page no longer erases calibrations.

## 0.20.0-dev

- Case fans are called "Chassis" in the interface.
- A pump or CPU fan that stalls above 30 % is noticed while calibrating, started again and kept above that point from then on.
- **Auto-tune with CPU load** for your own curves: reads their temperature at rest and under load and proposes the points (`/api/v1/loadtest`).

## 0.19.0-dev

- **All-in-one asks before measuring**: whether there is liquid cooling and what each connector cools, with **Spin** to find it. The pump and the CPU fan are then never stopped, not even while calibrating.
- New fan type **CPU cooler**: never stops or goes below 30 %, and 0 RPM sends it to 100 % with a warning.
- The curve editor shows the temperature the curve is reading now (with the average or the hottest of its sensors), marks it on the chart and shows each sensor's value.

## 0.18.0-dev

New, and three fixes to 0.17.9:

- A fan that was never calibrated is no longer driven below 35 %, where it could stand still without any warning.
- One wrong tachometer reading no longer makes the calibration repeat the whole table.
- Quiet, Balanced and Performance have their **own curves**, named after them and all made by the setup; they are read only. Custom has your curves: it starts from a copy of what was in use, and **New** copies the curve on screen.
- Each fan card has **Find it**: that fan runs at full speed for 15 s while the others stop (a pump keeps its minimum, and on a warm machine none is stopped).
- Saving from a page opened before a calibration finished no longer erases its results.

## 0.17.9

Stable release with everything since 0.15.2.

- **PFC is now Precision Fan Control**, "precision cooling for everyone", free software under **AGPL-3.0-or-later**.
- A new installation detects and measures every fan by itself. **All-in-one setup** in Settings does it again, after confirming.
- **Calibrate** each behaviour to the machine; for Custom it only measures. Behaviours are explained and applied with **Save**.
- Calibration waits for fans that react slowly. **If you calibrated before, calibrate again.**
- Charts show their values: live speed and temperature of each fan (10 s to 5 min), history from 1 minute to 7 days.
- Temperature cards on top, chosen by you. Easier custom curves. A "?" explains each option.
- A newer version is highlighted in About. **Factory reset** in Settings.

## 0.17.8-dev

- The motto is now "Precision cooling for everyone".

## 0.17.7-dev

- **Licence changed to AGPL-3.0-or-later** (copyright dasehe): free to use and improve; whoever distributes it, or offers a modified version over a network, must publish the source.

## 0.17.6-dev

- PFC now stands for **Precision Fan Control**: precision cooling for any platform. Binaries, services and paths keep their names.

## 0.17.5-dev

- Calibration learns how long a fan takes to react and waits for it (Dell controllers need about 11 s and then ramp slowly). Before, speeds could be recorded too early, showing false dips and a wrong maximum. Points slower than one with less power are measured again. Calibrate affected machines again.

## 0.17.4-dev

- Each fan chart in Overview also draws, in red and with its own scale, the temperature that fan follows.
- All-in-one setup is only in Settings; Overview no longer has the button.

## 0.17.3-dev

- While the password is still `admin` / `admin`, All-in-one and Settings say that missing drivers will not be installed and why, with a link to change it.

## 0.17.2-dev

- The installer no longer says the fans stay under BIOS control while it is measuring them.

## 0.17.1-dev

- The it87 driver download is retried after a network error.

## 0.17.0-dev

- A new installation runs the whole setup by itself: drivers, sensors, fans, measurement and the Automatic mode.
- **All-in-one setup** replaces "Detect and calibrate". It asks before overwriting the measured values, limits and curve assignment of the current fans (`reset_limits`).
- **Calibrate** per behaviour: measures the fans again and adapts that behaviour to the temperature the machine rests at. Behaviours now also differ in how fast fans speed up, slow down and how much hysteresis they use. For Custom it only measures.
- **Profiles** list in Settings, with Use and Calibrate.
- Fan settings show and edit all measured values, including "Slowest up to %" and "Full speed from %".
- Temperatures on top: CPU, GPU and board by default; any sensor can be added, renamed or removed (`ui_prefs.pinned_sensors`).
- A newer version is shown in colour in About, with a dot on the tab.
- **Factory reset** (Settings, Backup): back to a new installation, with `admin` / `admin`.
- A "?" next to each option explains it. "Unassigned headers" is now "Fan connectors not in use".

## 0.16.1-dev

- A short line says what the chosen behaviour does, also in the All-in-one dialog.
- Charts show their values: numbered axes that stay readable on a phone, and pointing at or touching a chart tells the value and time there.

## 0.16.0-dev

- **All-in-one setup** (Overview): detects every fan and sensor, measures all of them again, creates the curves and applies the chosen behaviour, with a Stop button and a report per fan. `POST /api/v1/autosetup/start` accepts `recalibrate` and `preset`; `POST /api/v1/autosetup/stop` is new.
- Each fan card in Overview draws its speed live, over the last 10 s, 30 s, 1 min or 5 min. The calibration curve moved into the fan's Settings.
- Easier custom curves: an **Edit curves** button next to Behaviour when Custom is selected, and the curve editor shows and changes which fans follow each curve.
- A new curve now reads the CPU as well as the virtual machine GPUs.
- Choosing BIOS mode while the setup runs ends it, instead of being switched back to Automatic.

## 0.15.5-dev

- History also shows the last 1, 5, 10 and 30 minutes, sampled every second and refreshed every few seconds.

## 0.15.4-dev

- Mode and Behaviour are shown only in Overview; History, Settings and About keep just the health badge.

## 0.15.3-dev

- Choosing a behaviour (Quiet, Balanced, Performance, Custom) no longer applies it at once: it is applied with **Save**, or dropped with **Discard**.

## 0.15.2

- **Two modes, BIOS and Automatic.** Automatic uses every sensor: host and virtual machines. Older configurations are converted.
- One **System** curve follows the CPU and the GPU of every virtual machine, including machines added later.
- **Behaviour**: Quiet, Balanced, Performance or Custom. Custom brings back your own setup. This replaces profiles.
- New, smaller interface: overview, history, settings; light and dark; phone layout; explicit Save; numbered curve points with editable temperature and power.
- No alert when a virtual machine was shut down on purpose (Proxmox is asked).
- Removed: multi-server switcher, panel reordering, duplicated config export/import, preserved unknown fields.
- **API 2**: `mode` is `bios` or `auto` (old names are accepted), `active_profile` became `preset`, profile and preserved-field endpoints are gone.

Fixed since the previews:
- A GPU's normal hotspot or memory temperature no longer starts emergency cooling.
- Restoring a backup that includes users now restores them, with their tokens and network settings.
- Webhook and ntfy addresses with `&` or `\` are no longer altered by the web interface.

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
