# RadioDeck – Beyond Packet Radio

Development goals, not release commitments:

| Stage | Goal |
| --- | --- |
| 0.1 | Connected AX.25 text chat (first VHF milestone) |
| 0.2 | Clean terminal and status LEDs; early mailbox and file acceptance |
| 0.3 | Hardware capabilities and optional telemetry |
| 0.4 | User-consented GPS and offline maps |
| 0.5 | Native Android app (parallel development where practical) |
| 0.6 | Full mailbox and offline messaging |
| 0.7 | Emergency communications dashboard |
| 0.8 | Station networking |
| 0.9 | Interoperable image and file transfer |
| 1.0 | Stable cross-platform release |

Hardware drivers should expose capabilities rather than assume that every
radio provides every measurement. PK-232MBX, N76 and RT99 support and their
actual capabilities must be verified individually. Missing telemetry is
shown as unavailable, not invented. Any remote telemetry is opt-in and
messages take priority over background reporting.

## Hardware discovery and capability contracts

The existing station backend abstraction now advertises supported features
to the browser. The PK-232 does not advertise battery, external-power sensing,
GPS or RF signal strength. Those fields remain hidden. Future Bluetooth
drivers must establish capabilities from verified device protocols, not
assumptions about N76 or RT99. USB/Bluetooth discovery and safe device
identification are a separate task: the current backend still requires
explicit device configuration and must never probe an unknown serial port
or enable transmission automatically.

## Emergency communications dashboard requirements

- Optional, explicitly shared position with measurement time and consent.
- Battery warning below 15% where the hardware reports a valid measurement.
- External supply interruption where supported.
- Unreachable or stale station indication, distinguishing missing reports
  from confirmed failure.
- Operator-selected emergency status and incoming mailbox notifications.
- Display age of the last known position; never claim it is current.
- Compact telemetry, changed values only where practical, with priority for
  ordinary messages. No automatic telemetry transmission is implemented yet.

The exact telemetry schema, capability negotiation and Bluetooth driver
protocols require separate implementation and testing. Start with local
simulation and consenting test stations; do not treat the dashboard as
a guaranteed emergency communications service.
