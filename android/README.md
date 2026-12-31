# RadioDeck Mobile — VERO field-test branch

Version 0.1.0-alpha.9 is an experimental **real-hardware** build based on the
published Android alpha.1 source. The separate unpublished desktop alpha.2 is
not merged here. No simulated responses are shown by the app.

## Hardware prerequisites and test

- VR-N76 or VR-N7500 with the VERO/Benshi command service (Classic SPP/GAIA, or BLE GATT). Other radios
  are not accepted as confirmed hardware. Device discovery alone is not a link.
- Close other radio control apps before connecting. Pair with the Android device
  if required; grant Nearby Devices permissions.
- Open Geräte, scan, select the paired radio, and try VERO Classic verbinden first. BLE is a separate alternative. Classic first tries SDP and then, if Android permits, alternate RFCOMM channels; every channel must respond to read-only GET_DEV_INFO before being accepted. The last confirmed channel is reused within the running process. BLE remains a separate alternative.
- Check stored-channel RX frequency, raw RSSI (0–15), battery percentage, and
  RX/TX status. Unsupported measurements stay blank. The channel value is not
  asserted to be live VFO frequency.
- The RX meter shows the radio's raw 0–15 RSSI, not calibrated S-units.
- Tap the displayed frequency to tune simplex FM (144–146 or 430–440 MHz).
  Uses direct frequency-mode control, not a memory-channel write.
  The device must confirm both requested RX/TX frequencies and the frequency-mode
  channel before sending. An unconfirmed tune is not treated as successful.
- TX fragments explicitly address the confirmed channel, including keypad VFO slots.
- RX monitoring parses direct AX.25 UI frames without starting an outbound session.
- Enter your licensed callsign under Setup and check the radio is on a suitable
  amateur packet channel before selecting Verbinden or Senden.
- Enter a remote callsign under Terminal and choose Verbinden. A session is
  marked connected only after receiving its UA response. Send up to 127 UTF-8
  bytes per text message; a line appears as sent after a corresponding remote ACK.
  UI and information frames carry PID F0. Unconfirmed packets do not appear sent.
- Abort a pending connect with Abbrechen. A temporary Bluetooth failure triggers
  up to five reconnect attempts in the foreground, without restoring any previous
  AX.25 session or queued traffic. The display stays awake while connecting or
  connected. A user-initiated connected-device foreground service keeps Bluetooth
  alive in the background where Android permits. AX.25 sessions and queued RF
  sends are paused/cleared when the activity is hidden; no session resumes automatically.
  Closing the app/controller or explicitly disconnecting stops the service.

The first driver handles direct modulo-8 AX.25 sessions with a window of one,
bounded retransmissions and simple RR/RNR/REJ handling. Hardware
interoperability, digipeater routing, extended mode, full BBS/mailbox protocol
and VFO control remain experimental or unimplemented. Local drafts remain local.
This alpha is not for emergency reliance. No RF hardware test is claimed.
Do not install over a differently signed APK without considering app data.

## Build and tests

JDK 17, Android SDK 35, Gradle 8.9.
```
gradle -p android :app:testDebugUnitTest :app:assembleDebug
```
GitHub Actions publishes the debug APK on successful build.
Offline unit tests cover protocol envelopes, reassembly, AX.25 encoding and the
difference between local send and remote acknowledgment.

Wire-format references (independent Kotlin implementation):
- https://benlink.kylehusmann.com/
- https://ylianst.github.io/HTCommanderSite/blogs/radio-command-protocol.html

Source remains GPLv2. This branch neither replaces the desktop build nor changes
the existing Go station.
