# Roadmap

## Open
- [ ] Long run on real hardware: review logs after weeks.
- [ ] AMD RDNA3 Linux guests on kernel 6.13+ (keep the fan spinning below 50 C): implemented, untested.
- [ ] ARM64 and Windows 10 / Server guests: built, untested.
- [ ] Apply DLLM integration (see INTEGRATION.md).
- [ ] Optional IPMI backend for server boards.
- [ ] Translations.

## Tuning under real load (games, virtual machines)
In this order:
- [x] Record a session and report it: peak temperatures and time spent high, reaction delay of the fans, hunting, which machines ran and how loaded they were.
- [x] Compare two sessions in one chart (before and after a change).
- [ ] Targets instead of curves ("GPU under 75 C, CPU under 70 C, as quiet as possible"): propose changes from the recordings.
- [x] Replay a new curve over a recorded session to see when the fans would have sped up.
- [x] Judge all the recordings of a game together and advise the behaviour that suits it.
- [ ] Which fan helps which temperature: vary them one at a time during a load.

The guest agent would also report GPU use and power draw, so load is known and not only temperature.

## Ideas for later
- [ ] Behaviour per virtual machine: switch to Performance when the gaming VM starts and back when it stops.
