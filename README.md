# RadioDeck

**Beyond Packet Radio. A browser-based packet radio station for amateur operators.**

RadioDeck brings a TNC front panel, a live packet monitor and an AX.25 terminal into a single Go application. Run it on a Linux station computer and operate it from a desktop or mobile browser. The web interface is embedded in the executable and works offline.

[Download v0.1.6-alpha.1](https://github.com/SerpensAlatus/RadioDeck/releases/tag/v0.1.6-alpha.1) · [VHF field test](docs/vhf-test.md) · [Station setup](docs/station.md) · [GPLv2](LICENSE)

![RadioDeck cockpit showing the simulated PK-232MBX, channel selector, activity graph and packet monitor](docs/images/cockpit.png)

*The screenshots use the built-in simulator. The current interface is primarily in German.*

## First VHF test

On 29 December 2026, the station operator reported a successful on-air VHF packet test between **RadioDeck with an AEA PK-232MBX in native AX.25 host mode** and a **VR-N76 running with HTCommander**. The [field notes](docs/vhf-test.md) describe the station setup, the scope of the test and how to check a separate packet capture.

## Try it without a radio

### Linux ARM64

Download the Linux ARM64 archive and `SHA256SUMS` from the [pre-release](https://github.com/SerpensAlatus/RadioDeck/releases/tag/v0.1.6-alpha.1) into the same directory.

```sh
sha256sum -c SHA256SUMS
tar -xzf radiodeck-v0.1.6-alpha.1-linux-arm64.tar.gz
cd radiodeck-v0.1.6-alpha.1-linux-arm64
./radiodeck -demo -backend simulation -listen 127.0.0.1:8080
```

Open [the cockpit](http://127.0.0.1:8080/). The `-demo` flag limits RadioDeck to an in-memory simulation with synthetic traffic and sample network nodes. It cannot open a serial device or contact a modem or LinBPQ.

### Build from source

Use Go 1.26.2 or newer. The repository includes the Go dependencies and browser assets. No JavaScript build step is required.

```sh
git clone --branch v0.1.6-alpha.1 https://github.com/SerpensAlatus/RadioDeck.git
cd RadioDeck
go build -mod=vendor -trimpath -o bin/radiodeck ./cmd/radiodeck
go build -mod=vendor -trimpath -o bin/ax25-check ./cmd/ax25-check
./bin/radiodeck -demo -backend simulation -listen 127.0.0.1:8080
```

## Operating the cockpit

<img align="right" src="docs/images/mobile.png" width="195" alt="Mobile layout with the simulated TNC and packet monitor">

**Monitor.** Follow incoming packets, filter by frame type, or pause scrolling to inspect a burst. The graph shows the last minute of RX and TX events. The LEDs reflect driver and channel state.

**Terminal.** Turn the channel dial or use the channel selector. For a simulated conversation, select the PK-232MBX front panel in demo mode, choose **TX ENABLE**, open **Terminal**, enter `TEST` and click **Verbinden** (connect). Send a line with **Senden** and look for the simulated echo. Use **Trennen** to disconnect.

**History.** The current station session retains up to 200 events in memory. Changing the hardware backend clears the channel state and history.

**Remote viewing.** The station API has no built-in sign-in. Use loopback or bind explicitly to a private LAN address for trusted local access. Anyone on that LAN can operate the cockpit; do not expose it through a public proxy or port forwarding. For access outside the LAN, use an SSH tunnel.

```sh
ssh -N -L 8080:127.0.0.1:8080 user@station.example.org
```

Replace the example login and host with your own.

<br clear="all">

## Development

[Roadmap](docs/roadmap.md) · [Experimental mailbox and attachment protocol](docs/bbs.md)

## Hardware and network support

| Equipment | What this alpha supports |
| --- | --- |
| AEA PK-232MBX | Linux serial access, native connected AX.25, incoming and outgoing links, text terminal, ten channels, monitor and manual ARM/DISARM |
| PK-232MBX receive profiles | Separate RAWHDLC and AX.25 MailDrop monitoring profiles |
| Digirig Mobile with Dire Wolf | Receive-only packet monitor over local KISS/TCP. Dire Wolf manages audio and PTT |
| LinBPQ | Optional local engine for radio links, AXIP, AXUDP and NET/ROM. RadioDeck manages saved nodes and displays ports, routes and sessions |
| VR-N76 with HTCommander | Peer station used in the VHF test. RadioDeck does not control the handheld |
| Simulator | Hardware-free cockpit, terminal echo, telemetry and network views |

**Before connecting hardware**, read the [station guide](docs/station.md). The native driver starts with transmit inhibited. It can change persistent TNC settings, including the station callsign. Supply your own callsign explicitly. `N0CALL` is a placeholder for simulation and tests. No Graywolf process or APRS-IS connection is required.

## Network

With a separately configured LinBPQ instance, the **Network** tab displays reachable nodes, routing tables, ports and active links. Saved nodes can reconnect after a link drops. Local packet operation remains available when internet connectivity fails. LinBPQ controls its own ports and may transmit independently of the cockpit's RX state.

![Simulated network with an active radio link, AXUDP and NET/ROM destinations, routes and ports](docs/images/routing.png)

See the [network configuration and API notes](docs/network.md) (German) for the FBB interface and connection policy.

## Development

```sh
go test -mod=vendor ./...
go vet -mod=vendor ./...
node --test webui/terminal.test.cjs
./bin/ax25-check < docs/examples/ax25-direkt.hex
```

The browser logic test uses Node.js. The last command checks a synthetic, direct AX.25 exchange offline.

## Roadmap

- Improve chat history and label messages with sender callsigns.
- Build **RadioDeck Mobile** for Android.
- Add more hardware TNCs and software modems.
- Develop BBS and mailbox services.
- Support file transfer over packet radio.
- Add IL2P and HF operating support.

## License and credits

RadioDeck is distributed under the [GNU General Public License, version 2](LICENSE). Parts of the AEA and AX.25 implementation come from Graywolf. See [NOTICE.md](NOTICE.md) for attribution, modifications and third-party licenses.
