# Roadmap

## Open
- [ ] Long run on real hardware: review logs after weeks.
- [ ] AMD RDNA3 Linux guests on kernel 6.13+ (keep the fan spinning below 50 C): implemented, untested.
- [ ] ARM64 and Windows 10 / Server guests: built, untested.
- [ ] Apply DLLM integration (see INTEGRATION.md).
- [ ] Optional IPMI backend for server boards.
- [ ] Translations (the interface is in English).
- [x] First automatic setup: stop no connector until the user says which one is the pump.

## Tuning under real load (games, virtual machines)
In this order:
- [x] Record a session and report it: peak temperatures and time spent high, fan swings, which machines ran, GPU hotspot.
- [ ] Report the reaction delay of the fans.
- [x] Compare two sessions in one chart (before and after a change).
- [x] Goals instead of curves (quieter, balanced, coolest): propose a curve from the recordings, learning by trying fan speeds.
- [ ] Own temperature targets per goal.
- [x] Replay a new curve over a recorded session to see when the fans would have sped up.
- [x] Judge all the recordings of a game together and advise the behaviour that suits it.
- [x] Thermal Impact Analysis which temperature: vary them one at a time during a load.

- [x] The guest agent reports processor and GPU use and power draw, so load is known and not only temperature.

## Ideas for later
- [ ] Behaviour per virtual machine: switch to Performance when the gaming VM starts and back when it stops.
