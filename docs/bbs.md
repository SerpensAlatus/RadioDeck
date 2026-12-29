# Experimental RadioDeck BBS

First mailbox and attachment prototype for the native PK-232 AX.25 backend.
It is disabled by default; add `-bbs-dir /path/to/private/mailbox` to an
existing native station command with `-native-tx` and loopback HTTP.
The operator must still ARM the radio. No automatic ARM or outbound connection
is performed. Inbound and outbound connected peers may explicitly request the
service. Ordinary chat is not interpreted as a mailbox command.

Open Terminal → Mailbox & Dateien to send a request, upload a small file to
another RadioDeck BBS, or view/download local received messages and attachments.
The local mailbox HTTP endpoint is loopback-only; keep it off public proxies.
The station callsign is not an authentication mechanism. Radio contents are
not confidential.

## Radio protocol (prototype, not YAPP)

Each command is a separate printable ASCII information frame (optional trailing
CR). Send one at a time and wait for the corresponding reply.

- `BBS` or `BBS HELP`: command menu.
- `BBS MAIL Hello station`: store a message for the local operator.
- `BBS PUT test.txt 3 <64 hex SHA256 digits>`: start an upload.
- `BBS DATA 0 616263`: send bytes at offset 0, each encoded in two hex digits.
- `BBS END`: commit only after length and SHA-256 match.
- `BBS ABORT`: discard pending upload.

Maximum file size: 16 KiB, chunk size: 80 bytes, total stored records: 100.
Partial uploads are in memory and discarded on link/session changes. Only
completed records appear in the local mailbox. No stored file is executed.
The prototype's hex representation favors compatibility with text terminals,
not RF efficiency. YAPP and binary streaming with interoperability testing
are future work. There is no remote reading of received personal mail.

Application replies (`BBS OK ...`) acknowledge the relevant BBS operation,
unlike a TNC's acceptance of outbound data. No automatic retry is attempted
if a response is missing. Test on a controlled station before unattended use.

## Interactive use from an ordinary packet terminal

Connect to the configured station and send `BBS` to enter the menu. The
following commands can then be entered without the BBS prefix, one per
frame, until `QUIT` returns the connection to normal chat:

| Command | Result |
| --- | --- |
| HELP | Display available commands |
| PING | Receive an application-level PONG |
| INFO | Read BBS protocol capabilities |
| NEWS | Read the station operator's explicitly public bulletin |
| MAIL Hello | Leave a message in the station's local inbox |
| QUIT | Leave BBS mode (the AX.25 link stays connected) |

The browser's local mailbox panel lets the station operator publish a short
public bulletin for NEWS. It is not a private message and is readable by
any connected peer. Only the local browser can change it; RF commands cannot
modify settings, invoke programs or control station hardware.
