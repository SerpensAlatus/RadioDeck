# Experimental RadioDeck BBS

First mailbox and attachment prototype for the native PK-232 AX.25 backend.
It is disabled by default; add `-bbs-dir /path/to/private/mailbox` to an
existing native station command with `-native-tx`. Omit `-ax25-peer` for open BBS access by any callsign. ARM verifies CFROM ALL; DISARM restores CFROM NONE.
The operator must still ARM the radio. No automatic ARM or outbound connection
is performed. Confirmed inbound connections get a one-time welcome with instructions to type BBS, followed by configured NEWS, while the operator has explicitly armed TX. Connections remain ordinary chat until BBS is explicitly requested. QUIT returns to normal chat.

Open Terminal → Mailbox & Dateien to send a request, upload a small file to
another RadioDeck BBS, or view/download local received messages and attachments.
Set `-listen 192.168.1.10:8767` (replace the IP with your Pi LAN address) for LAN administration. The cockpit has no authentication; every trusted LAN client can administer the station. Keep it off public proxies and untrusted networks.
The station callsign is not an authentication mechanism. Radio contents are
not confidential.

## Radio protocol (prototype, not YAPP)

Each command is a separate printable ASCII information frame (optional trailing
CR). Send one at a time and wait for the corresponding reply.

- `BBS` or `BBS HELP`: command menu.
- `BBS MAIL [recipient]`: begin a message, then enter recipient, subject and body. Save with `/EX`; cancel with `/ABORT`.
- `BBS PUT test.txt 3 <64 hex SHA256 digits>`: start an upload.
- `BBS DATA 0 616263`: send bytes at offset 0, each encoded in two hex digits.
- `BBS END`: commit only after length and SHA-256 match.
- `BBS ABORT`: discard pending upload.

Maximum file size: 16 KiB, chunk size: 80 bytes, total stored records: 100.
Partial uploads are in memory and discarded on link/session changes. Only
completed records appear in the local mailbox. No stored file is executed.
The prototype's hex representation favors compatibility with text terminals,
not RF efficiency. YAPP and binary streaming with interoperability testing
are future work. Addressed mail can be listed and read by the matching connected callsign; AX.25 callsigns are not authentication and radio contents are public. Old unaddressed messages stay visible in the local admin inbox.

Application replies (`BBS OK ...`) acknowledge the relevant BBS operation,
unlike a TNC's acceptance of outbound data. No automatic retry is attempted
if a response is missing. Test on a controlled station before unattended use.

## Interactive use from an ordinary packet terminal

Connect to the configured station. The welcome explains how to open the BBS. Type `BBS` to enter the menu, then `board` to see the directory, `board 1` (or `board all`) to open a board, then `read 1`. Type `MORE` for the next page. Commands, callsigns, board names and record IDs are case insensitive; message text, subjects and filenames retain their original case. Explicit `BBS` still opens the service manually. The following commands can be entered without the BBS prefix until `QUIT` returns the connection to normal chat:

| Command | Result |
| --- | --- |
| HELP | Display available commands |
| PING | Receive an application-level PONG |
| INFO | Read the station operator’s public description |
| NEWS | Read the station operator's explicitly public bulletin |
| MAIL | Compose an addressed message; only /EX saves it |
| INBOX | Select personal mail for the connected callsign |
| LIST [number] | List an entry in the selected board or inbox |
| LIST board | Select a board by name and list its first entry |
| READ number [page] | Read an entry by its displayed number in the selected board or inbox |
| MORE / NEXT / N | Read the next page of the last selected entry |
| BOARD | Show the numbered public board directory |
| BOARD name-or-number [article] | Open a board and list an article |
| BOARD /page | Show another directory page, e.g. board /2 |
| BREAD id [page] | Read a public post; long posts are returned in numbered pages |
| QUIT | Leave BBS mode (the AX.25 link stays connected) |

The browser's local mailbox panel lets the station operator publish a short
public bulletin for NEWS. It is not a private message and is readable by
any connected peer. Only the local browser can change it; RF commands cannot
modify settings, invoke programs or control station hardware.


## SYSOP console

Select the **BBS** tab to manage messages, received files, public boards,
INFO and NEWS. The browser can compose an offline message for a callsign,
reply to an existing message, remove stored records, and publish, edit or
remove public posts. Create named boards independently, including empty boards. Deleting the final post leaves its board intact. Only empty boards can be deleted. Existing posts automatically migrate into the catalog.

NEWS appears after the automatic greeting on confirmed inbound AX.25 connect, and on explicit BBS/NEWS requests. HELP shows the context-specific menu. No greeting is sent on an outbound connect or while disarmed. Explicit READ/BREAD record IDs and the older BOARDS [page] spelling remain accepted for older clients; the interactive menu advertises only BOARD.
INFO and NEWS currently support 200 printable ASCII
characters. Mail and public post subjects support 100 characters; both bodies support 4096 characters. The station operator should not
publish personal or sensitive information. There is no automatic forwarding
and no authentication of callsign ownership.

## Direct file transfer outside BBS mode

The Terminal's **Datei direkt senden** control uses the `FILE` protocol,
without entering BBS mode. It is an independent per-connection upload
session using the same bounded, verified storage engine. The receiver
must enable the file/mailbox service with `-bbs-dir`. Replies are
`FILE OK ...`. File format is not restricted; a small image can be sent as
a file. The 16 KiB limit still applies and no automatic image preview is
provided. Stored direct files are available to the receiver in the SYSOP
console. This is not a YAPP implementation.

Public posts support up to 4096 Unicode characters locally, with German umlauts transliterated on RF readout and unsupported glyphs replaced by question marks. Long posts use numbered BREAD pages (each reply fits a frame). The LCD alternates MYCALL with unread mail, files and station alarms. The sysop can mark individual entries as read; read state persists on disk. Weather alerts are not connected yet.
