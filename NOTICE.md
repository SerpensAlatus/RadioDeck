# RadioDeck licensing and attribution

RadioDeck is distributed under the GNU General Public License, version 2. The complete terms and warranty disclaimer are in [LICENSE](LICENSE).

## Graywolf

The RadioDeck Go implementation includes code from [Graywolf](https://github.com/chrissnell/graywolf), revision `5c09fd9b47c1734ce359d375939552a1adc7bb53`, distributed under GPL version 2. The original authors and contributors retain their rights.

| Upstream source | RadioDeck location |
| --- | --- |
| `pkg/aea` | Host framing, sessions, diagnostics, autobaud, MailDrop handling and associated tests in `internal/aea` |
| `pkg/aeaserial` | Linux serial transport, platform stub and related tests in `internal/aeaserial` |
| `pkg/ax25` | `address.go`, `frame.go`, `frame_test.go` and `parse_via_test.go` in `internal/ax25` |

RadioDeck adaptations through 29 December 2026 include package imports, serial ownership and line handling, integration with the station backend, and sanitized tests and documentation. Changed upstream files carry a dated notice. RadioDeck runs independently of the Graywolf service.

## Included Go dependencies

- [github.com/coder/websocket v1.8.14](vendor/github.com/coder/websocket/LICENSE.txt) · Copyright (c) 2025 Coder. ISC license.
- [golang.org/x/sys v0.42.0](vendor/golang.org/x/sys/LICENSE) · Copyright 2009 The Go Authors. BSD three-clause license.

The Linux ARM64 distribution includes these dependency licenses at the paths above and the Go runtime license in the `licenses` directory. The corresponding source, embedded web assets and vendored modules are available from the [same release tag](https://github.com/SerpensAlatus/RadioDeck/tree/v0.1.6-alpha.1).

## External software and equipment

Dire Wolf, LinBPQ and HTCommander are separate projects. They are not bundled. Hardware and software names identify compatible equipment or test configurations. Screenshots show RadioDeck's own web interface with generated demonstration traffic.
