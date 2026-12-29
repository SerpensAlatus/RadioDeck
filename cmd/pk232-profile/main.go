package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"radiodeck/internal/aea"
	"radiodeck/internal/aeaserial"
	"time"
)

// trace records bounded tails only; serial bytes can contain private traffic.
type trace struct {
	aea.DiagnosticPort
	tx, rx []byte
}

func tail(old, add []byte) []byte {
	old = append(old, add...)
	if len(old) > 1024 {
		old = append([]byte(nil), old[len(old)-1024:]...)
	}
	return old
}
func (t *trace) Read(p []byte) (int, error) {
	n, e := t.DiagnosticPort.Read(p)
	t.rx = tail(t.rx, p[:n])
	return n, e
}
func (t *trace) Write(p []byte) (int, error) {
	n, e := t.DiagnosticPort.Write(p)
	t.tx = tail(t.tx, p[:n])
	return n, e
}
func (t *trace) dump() {
	fmt.Fprintf(os.Stderr, "HEX TX (letzte max. 1024 Bytes): % X\nHEX RX (letzte max. 1024 Bytes): % X\n", t.tx, t.rx)
}
func run() int {
	device := flag.String("device", "", "serial device")
	baud := flag.Int("baud", 9600, "serial baud")
	fixed := flag.Bool("fixed-rts", true, "assert RTS and DTR; otherwise RTS/CTS")
	terminalRX := flag.Bool("terminal-rx", false, "Nur bei bekanntem Terminal-Kommandomodus: XMITOK OFF setzen und natives RX-Profil prüfen")
	rawRX := flag.Bool("raw-rx", false, "Nur aus bekanntem RAWHDLC HOST $01 mit ausgeschaltetem Funkgerät: XMITOK OFF und natives RX-Profil")
	resume := flag.Bool("resume-terminal", false, "resume after HOST OFF; send CTRL-X to a terminal-mode device with CANLINE $18")
	verbose := flag.Bool("hex", false, "show bounded TX/RX hex even on success")
	flag.Parse()
	rx := *terminalRX || *rawRX
	if (*terminalRX && *rawRX) || (rx && (*resume || flag.Arg(0) != "native-ax25")) || *device == "" || flag.NArg() != 1 || (flag.Arg(0) != "rawhdlc" && flag.Arg(0) != "native-ax25") {
		log.Print("usage: pk232-profile -device DEVICE [-resume-terminal|-terminal-rx|-raw-rx] [-hex] rawhdlc|native-ax25")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	port, err := aeaserial.OpenWithLineMode(ctx, *device, *baud, *fixed)
	if err != nil {
		log.Print(err)
		return 1
	}
	defer port.Close()
	p, ok := port.(aea.DiagnosticPort)
	if !ok {
		log.Print("serial read deadlines unavailable")
		return 1
	}
	tr := &trace{DiagnosticPort: p}
	if *rawRX {
		err = aea.PrepareRawToNativeRX(ctx, tr, func(msg string) { log.Print(msg) })
	} else if *terminalRX {
		err = aea.PrepareNativeRX(ctx, tr, func(msg string) { log.Print(msg) })
	} else if *resume {
		err = aea.ResumeProfileFromTerminal(ctx, tr, flag.Arg(0))
	} else {
		err = aea.SwitchProfile(ctx, tr, flag.Arg(0))
	}
	if err != nil {
		log.Printf("Profilwechsel fehlgeschlagen; aktueller TNC-Zustand kann ungewiss sein: %v", err)
		if *verbose || !rx {
			tr.dump()
		}
		return 1
	}
	if *verbose {
		tr.dump()
	}
	log.Printf("Profil %s verifiziert; HPOLL ON, KISS OFF, XMITOK OFF", flag.Arg(0))
	return 0
}
func main() { os.Exit(run()) }
