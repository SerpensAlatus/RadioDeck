# Network · RadioDeck ab 0.1.5-dev

## Zuständigkeiten

RadioDeck ist die Bedienoberfläche und verwaltet das lokale Verzeichnis, Bedienerfreigaben, Verbindungszustände und Wiederholungen. LinBPQ läuft separat im Hintergrund. Es verwaltet die AX.25-Links, Porttreiber, NODES-Broadcasts und NET/ROM-Routen. Die beiden Prozesse sind über den transparenten [FBBPORT des LinBPQ-Telnet-Servers](https://www.cantab.net/users/john.wiseman/Documents/TelnetServer.htm) verbunden. RadioDeck startet und beendet keine Systemdienste und überschreibt keine LinBPQ-Konfiguration.

Der Tab **Station** bedient weiterhin den Simulator, den PK-232MBX im nativen Hostmode oder in den beiden Empfangsprofilen und den Dire-Wolf-KISS-Monitor. Der Tab **Network** steuert die Ports von LinBPQ. Die Auswahl im einen Tab schaltet den anderen Pfad nicht um.

**Auch bei lokaler Simulation oder RX ONLY kann LinBPQ über seine eigenen Ports senden.** Das betrifft auch autonomes Routing und konfigurierte Beacons. Das Abschalten der RadioDeck-Verbindungsfreigabe sperrt solche Funktionen der Engine nicht. Der native PK-232-Port darf nur einen Besitzer haben. RadioDeck übergibt diesen Port nicht an LinBPQ.

## Einrichtung

1. RadioDeck mit `-listen 127.0.0.1:8080` starten. Ohne weitere Optionen ist die lokale Node-Verwaltung verfügbar. Für mobile Bedienung den lokalen Webzugang per SSH-Tunnel erreichbar machen. Die API hat keine eigene Benutzeranmeldung.
2. In einem separat eingerichteten LinBPQ einen FBBPORT und einen dedizierten Benutzer ohne Anwendungsweiterleitung und ohne SYSOP-Rechte vorsehen. Der Benutzer muss die Node-Kommandoebene erreichen. Der Zugriff auf den FBBPORT sollte auf den lokalen Rechner begrenzt bleiben. Zugangsdaten werden dort im Klartext übertragen. RadioDeck akzeptiert ausschließlich numerische Loopback-Adressen für diese Schnittstelle.
3. Das Passwort als einzelne Zeile in einer nur für das Dienstkonto lesbaren Datei hinterlegen. Das im LinBPQ-Benutzereintrag konfigurierte Rufzeichen bestimmt die ausgehende Identität. Das lokale `-mycall` stellt sie nicht ein.
4. Über die folgenden Optionen zunächst den Tabellenabruf aktivieren. Den Pfad und den Benutzernamen an das eigene System anpassen.

```sh
./bin/radiodeck \
  -listen 127.0.0.1:8080 -backend simulation \
  -linbpq-fbb 127.0.0.1:8011 -linbpq-user deck \
  -linbpq-password-file "$HOME/.config/radiodeck/fbb.password"
```

5. Für den Verbindungsbetrieb zusätzlich `-linbpq-connect` setzen. Diese Option erlaubt auch Funkpfade. Sie baut selbst keine Verbindung zu einem entfernten Node auf. Unter **Network** einen Eintrag speichern, **Verbinden** wählen und den Pfad bestätigen. **Trennen** oder **Abbrechen** beendet auch die Wiederholungen.

Pro aktiver Verbindung braucht RadioDeck einen eigenen FBB-Stream und für Tabellenabfragen kurzzeitig einen weiteren. Die Anzeige unter **LinBPQ-Sitzungen** enthält deshalb auch den abfragenden Benutzer. Unter **Aktive AX.25-Links** können nach dem Trennen noch von LinBPQ verwaltete Inter-Node-Links stehen. RadioDeck trennt nur selbst aufgebaute Sitzungen.

## Pfade und Zuordnungen

| Auswahl | Erforderlich | Verhalten |
| --- | --- | --- |
| AXIP | BPQAXIP-Port, Host oder IPv4 | Prüft die Zuordnung für IP-Protokoll 93. LinBPQ benötigt Zugriff auf Raw-Sockets. |
| AXUDP | BPQAXIP-Port, Host oder IPv4 und UDP-Zielport | Prüft die UDP-Zuordnung einschließlich Zielport. Der lokale UDP-Listener gehört zur LinBPQ-Konfiguration. |
| Funk | LinBPQ-Portnummer eines eingerichteten AX.25-Funkports | Prüft die Existenz des Ports. Der Betreiber legt durch die LinBPQ-Konfiguration fest, welcher Port tatsächlich mit einem Funkgerät verbunden ist. |
| NET/ROM | Zielrufzeichen mit SSID | Prüft die Route zum Ziel. Die Engine wählt den nächsten Hop dynamisch. Auch eine Funkroute ist möglich. |

Die Angaben **LinBPQ-Port** und **UDP-Zielport** haben verschiedene Bedeutungen. Die erste Zahl ist die logische Schnittstelle in der Portliste. Die zweite ist der Netzwerkport der Gegenstelle.

Für AXIP und AXUDP erzeugt **Zuordnungen für bpq32.cfg** passende MAP-Zeilen. Vor dem ersten Connect müssen sie auf der Engine eingerichtet sein. Das folgende Beispiel zeigt die Struktur innerhalb von CONFIG eines [BPQAXIP-Ports](https://www.cantab.net/users/john.wiseman/Documents/BPQAXIP.htm). Es verwendet ausschließlich Dokumentationsadressen.

```text
UDP 10093
BROADCAST NODES
MAP TEST1-1 192.0.2.10 UDP 10093 B
MAP TEST2-1 192.0.2.20 B
```

Die Gegenstelle braucht eine passende Rückzuordnung, auch für das beim direkten Connect verwendete Rufzeichen. RadioDeck vergleicht vor jedem IP-Verbindungsversuch die Daten mit AXRESOLVER. Fehlende, mehrdeutige oder abweichende Einträge verhindern den Connect. Für ein Ziel ohne SSID wird eine explizite Zuordnung mit SSID 0 ausgegeben. Ein gespeicherter Hostname muss zur Konfiguration passen. RadioDeck löst den Host nicht über einen eigenen Internetdienst auf.

Für Funk über Digirig kann LinBPQ einen separat konfigurierten [KISS-Port über TCP](https://www.cantab.net/users/john.wiseman/Documents/KISS.html) zu Dire Wolf verwenden. Der direkte RadioDeck-Monitor bleibt ein reiner Leser. Für Parameter und Qualitätswerte von Funk- und Internetports gilt die [LinBPQ-Konfiguration](https://www.cantab.net/users/john.wiseman/Documents/BPQCFGFile.html).

Direktverbindungen verwenden die feste Portnummer und einen erzwungenen Layer-2-Connect. Beim NET/ROM-Connect verwendet RadioDeck das Rufzeichen ohne feste Portnummer. Die [Node-Kommandos](https://www.cantab.net/users/john.wiseman/Documents/NodeCommands.html) liefern die Tabellen für erreichbare Nodes, Nachbarn, Ports, Links und Teilnehmer. Die NODES-Liste ist eine Routinginformation. Eine bestätigte Verbindung ist erst am Status **Verbunden** erkennbar. Aus der Liste lässt sich ein Rufzeichen als NET/ROM-Eintrag übernehmen. Es gibt keine freie Kommandoeingabe über diese API.

## Ausfälle und Persistenz

- Die Engine wird lokal alle 20 Sekunden abgefragt, bei Fehlern alle 10 Sekunden. Die Oberfläche kennzeichnet den letzten gültigen Tabellenstand bei Ausfall. **Aktualisieren** fordert eine neue Abfrage an.
- Jede bestätigte Verbindung hat einen eigenen Ablauf. Bei aktivierter Wiederverbindung beginnt nach einem Abbruch nach 10 Sekunden der nächste Versuch. Nach erfolglosen Versuchen verdoppelt sich die Wartezeit bis höchstens fünf Minuten. Eine erfolgreiche Verbindung setzt sie zurück. Auch die Abmeldung eines Nodes bei weiter offenem TCP-Stream wird erkannt.
- Der Ausfall eines IP-Ziels sperrt weder andere Verbindungen noch den lokalen TNC. Webdateien und Node-Verzeichnis sind lokal verfügbar. LinBPQ kann über funktionsfähige Funkports weiterarbeiten. Eine direkte IP-Verbindung wechselt nie automatisch auf Funk. Dynamisches Ausweichen im NET/ROM-Netz hängt von den Routen der Engine ab.
- Die Datei liegt standardmäßig unter `os.UserConfigDir()/radiodeck/nodes.json`, unter Linux normalerweise in `~/.config/radiodeck/`. Über `-network-file` lässt sie sich verlegen. Änderungen werden per temporärer Datei und Umbenennung gespeichert. Nur eine RadioDeck-Instanz pro Datei betreiben. Einträge, Dienstziele und Wiederverbindungsoptionen bleiben erhalten. Nach einem Neustart erfolgen keine unbestätigten Connects.

## API und vorbereitete Dienste

`GET /api/network` liefert den Engine-Status, die letzte Abfragezeit, Tabellen, gespeicherte Ziele mit Verbindungszustand und eine Revision. `POST /api/network` erwartet JSON mit einer Aktion. Bei Änderungen muss `revision` dem zuletzt gelesenen Wert entsprechen. Bei HTTP 409 die Einträge neu prüfen.

| Aktion | Felder |
| --- | --- |
| `save` | `node` mit `call`, `kind`, optional `port`, `host`, `udp`, `retry` und Dienstzielen. Zum Bearbeiten die bisherige `id` mitgeben. |
| `connect` | `id` und `confirm: true`. Der Verbindungsaufbau läuft asynchron. |
| `disconnect` | `id` |
| `delete` | `id` eines inaktiven Eintrags |
| `refresh` | Keine weiteren Felder |

Die Felder `mailbox`, `convers` und `forward` speichern Zielrufzeichen und die vorgesehene Weiterleitung. Ein Forwarding-Partner benötigt ein Mailboxziel. Nachrichtenspeicher, Abgleich und Weiterleitung sind noch inaktiv.

`internal/sysop` enthält eine isolierte Ed25519-Prüfung für einmalige, sitzungsgebundene Leseanfragen zu Status und Routen. Eine Challenge läuft nach 90 Sekunden ab und verfällt bereits beim ersten Prüfversuch. Der öffentliche Schlüssel muss aus einer lokalen Vertrauensquelle stammen. Es gibt noch keine Schlüsselverwaltung, keinen RF-Empfänger für SYSOP-Nachrichten und keinen Befehlsausführer. Diese Vorbereitung gewährt keine Rechte am LinBPQ-System.

## Teststand

Unter Linux ARM64 wurden mit LinBPQ 6.0.25.41 zwei getrennte Testinstanzen in einem isolierten Loopback-Netz verwendet. Getestet wurden AXIP, AXUDP, Routing nach dem NODES-Austausch, Wiederverbindung nach entferntem Logout und ein virtueller AX.25-Pfad über zwei gekoppelte KISS/TCP-Ports. Die UI-Bedienlogik wurde mit einem nachgebildeten DOM geprüft. Es gab keinen Zugriff auf reale Funkgeräte, öffentliche Nodes oder die laufende Stationskonfiguration.
