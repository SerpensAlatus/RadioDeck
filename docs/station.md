# Station setup

Start with the [simulator](../README.md#try-it-without-a-radio) to get familiar with the controls. The examples below assume a build in `bin/`. For the Linux ARM64 archive, use `./radiodeck` instead of `./bin/radiodeck`.

## Native PK-232MBX

The native serial driver targets Linux. It requires exclusive access and checks the open file descriptors of other processes. If it cannot verify ownership, it refuses to open the adapter. Use a dedicated station account with the necessary serial and process-inspection permissions. A shared serial console, another packet service or a host that hides other processes can prevent startup.

1. Keep the transmitter disabled during setup. If you cannot disconnect PTT, leave the radio off while configuring the powered TNC. Record the current settings before making changes.
2. Confirm the TNC is already in packet mode with HOST `$03`, KISS OFF and RAWHDLC OFF. Check that the channels are idle and identify the correct serial adapter. Do not run a conversion tool on a TNC already in native mode.
3. Set the shell variables `RD_DEVICE` and `RD_CALL` to your own device path and station callsign. The example uses a 9,600 baud 8N1 serial link and fixed RTS/DTR. Verify those line settings against your installation. The RF modem rate is a separate setting.
4. Start in receive-only mode.

```sh
./bin/radiodeck -listen 127.0.0.1:8080 \
  -backend pk232 -aea-profile native-ax25 \
  -aea-device "${RD_DEVICE:?Set your serial adapter path}" \
  -aea-baud 9600 -aea-fixed-rts \
  -mycall "${RD_CALL:?Set your station callsign}" -native-tx=false
```

Open [the cockpit](http://127.0.0.1:8080/) and check for **polling**, **DISARMED**, **XMITOK OFF**, a locked ARM control, ten idle channels and TX zero. Inspect the monitor for received packets. A working browser connection alone cannot establish TNC readiness.

The native driver may set HPOLL, MYCALL and MONITOR. A previously disabled monitor is set to level 4. The example address `N0CALL` in the public build is for demonstrations. Never use it as your on-air identity.

### Manual transmit control

Only enable the transmit controls for a supervised session. Once the receive path has been verified, shut down the previous process before restarting with `-native-tx=true`. Startup still requires the TNC to report XMITOK OFF. The operator must select **ARM** and confirm. XMITOK ON allows the TNC to respond autonomously. Check beacons, incoming connection filters, digipeating, MailDrop and other automatic features first.

The terminal reports connection state per channel. A local command acknowledgement confirms acceptance by the TNC. Wait for the connected state and check the peer callsign. When finished, disconnect, check for zero outstanding packets and select **DISARM**. Confirm XMITOK OFF. Closing a browser tab does not inhibit the transmitter. If the serial link fails, treat the transmit state as unknown.

The optional `-ax25-peer` profile is for a direct, supervised 1,200 baud test. It requires a different peer with an explicit SSID from 1 to 15. It verifies idle channels and disabled automatic traffic, and can change HBAUD, AX25L2V2, MONITOR, MCON, CMSG, MailDrop and connection filters. Some settings persist. Incoming connections require the matching peer filter. This profile blocks standalone mode and LinBPQ integration. Use the normal native profile if you need to preserve an existing mailbox configuration.

### Deployment

The [systemd example](../deploy/radiodeck-pk232.service.example) is a template. Replace both device placeholders and the callsign, place the executable at the indicated path, and provide the site-specific `check-pk232` preflight command. It must return a nonzero exit code if any competing service is active. The template runs with manual ARM disabled. The distribution omits the original station's service-control scripts, node database and local configuration.

## Digirig Mobile with Dire Wolf

Configure Dire Wolf and the audio interface separately. For a local KISS/TCP listener on port 8001, run the following command.

```sh
./bin/radiodeck -listen 127.0.0.1:8080 \
  -backend digirig -direwolf-kiss 127.0.0.1:8001
```

The RadioDeck KISS client is receive-only. A connected TCP socket indicates a working transport. Check for actual packets to confirm reception. Dire Wolf and any independent station software retain their own transmit controls.

## Network and access

Use one owner per device. Never assign the same serial port to RadioDeck and LinBPQ. The optional [LinBPQ connection](network.md) uses a separate local interface. The station API and web interface are intended for a trusted local operator. Do not expose them to the public internet.
