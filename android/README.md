# RadioDeck Mobile — Android

Native Kotlin / Jetpack Compose companion for RadioDeck, with a fully offline
demo mode. This is the first development alpha, not yet a radio modem or
an emergency communications application.

## Features in 0.1.0-alpha.1

- Dark station cockpit, callsign/SSID profile, separate connection status and
  text-only terminal. Local demo echo with sender and receive time.
- Local mailbox drafts stored on the phone; no claimed remote delivery.
- Bluetooth discovery of bonded and nearby BLE devices, with permission handling.
  Discovery does **not** connect to or control a radio.
- Real phone battery reading when available; radio-specific fields remain hidden.
- A transport interface and capability model for future drivers.

No internet permission, real RF transmission, GPS location collection, or
background scanning in this alpha. No shared server, Graywolf or APRS-IS required.
The simulated target TEST is not a real RF contact.

## Run or build

Install JDK 17, Android SDK Platform 35 and Gradle 8.9, or open the android
directory in Android Studio (AGP 8.7.3 / Kotlin 2.0.21).

From the repository root:

    gradle -p android :app:testDebugUnitTest :app:assembleDebug

The debug APK is written to
`android/app/build/outputs/apk/debug/app-debug.apk`. GitHub Actions also
attempts this build and publishes a debug APK artifact when successful.
Minimum Android: 8.0 (API 26). An APK is signed with a development key and
must not be treated as a production release.

## Manual smoke test

1. Start the app without Bluetooth granted. Check that the station shows SIMULATION
   and TX gesperrt. Open Terminal, enter TEST, connect, send text, and verify
   the local demo reply. Disconnect and verify send is disabled.
2. Open Mailbox, save a draft, close/reopen the app, open the draft and delete it.
3. Save a callsign in Setup while disconnected. Reopen app and verify it persists.
4. Open Geräte, decline permission and verify the app remains usable. Grant it
   later, scan and check device list. Do not interpret discovery as connection.
5. Exit the app while scanning; the scan must stop.

## Next milestone: actual connected AX.25

Verify VR-N76 and RT99 device protocol / supported Bluetooth services against
the manufacturer's specifications and interoperability testing. Add a dedicated
adapter for confirmed capabilities, then receive-only and explicitly enabled
transmit testing against the station's PK-232MBX. The device discovery result
must never be used to guess an unsupported driver or mark a link connected.

Follow-up: remote mailbox, on-demand opt-in location exchange, offline map,
device telemetry, APRS and other supported transports. Unsupported values
must remain absent, not fabricated. Keep station status out of the conversation.

The existing Go station remains untouched. Follow the repository GPLv2 license.
