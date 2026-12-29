# VHF field test · 29 December 2026

**Result — successful over-the-air VHF packet test, reported by the station operator.** The tested development build is the basis for `v0.1.6-alpha.1`.

## Signal path

| Station | Configuration |
| --- | --- |
| RadioDeck | Linux ARM64 station computer with the browser cockpit and an AEA PK-232MBX in native AX.25 host mode |
| VHF radio | Kenwood TM-V7E connected to the PK-232MBX |
| Peer | VR-N76 with HTCommander |
| Packet link | 1,200 baud on VHF |
| Computer to TNC | 9,600 baud, 8N1 with fixed RTS/DTR |

The PK-232MBX handled the AX.25 link. RadioDeck used the TNC's native channel interface. The setup used HOST `$03`, RAWHDLC OFF and HPOLL ON. During the receive-only check, the cockpit reported XMITOK OFF, ten idle channels and an increasing monitor count with TX at zero.

## What the evidence covers

The operator confirmed the VHF test. The public release omits station identifiers, the operating frequency, traffic contents and local configuration. The README images come from an isolated simulation. No raw field capture is included, so the exact on-air frame sequence, retransmissions and performance are unverified here.

The automated tests use a simulated TNC to exercise incoming and outgoing connections, text in both directions, disconnects and the transmit interlock. A separate offline checker verifies a clean modulo-8 exchange. To run it after building from source, use the following command at the repository root.

```sh
./bin/ax25-check < docs/examples/ax25-direkt.hex
```

The [example](examples/ax25-direkt.hex) is synthetic. It contains SABM, UA, an I-frame in each direction, RR acknowledgements, DISC and a final UA. The checker accepts one raw hex frame per line without flags, KISS framing or FCS. It also reads HTCommander clipboard lines containing `| HEX=` and supported TncFrag4 records.

For a real capture, select one complete direct connection in chronological order. The checker expects both directions and at least one separate RR. Retries, unrelated packets or a link that uses only piggybacked acknowledgements can cause a valid exchange to fail this strict check. A serial acknowledgement from the TNC alone cannot establish that the peer displayed a message.
