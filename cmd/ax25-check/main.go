// ax25-check verifies a clean, direct, modulo-8 terminal exchange offline.
// It has no transport, network, modem, or serial interface.
package main

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"radiodeck/internal/ax25"
)

func main() {
	if err := check(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Accept raw hex, HTCommander clipboard lines or saved TncFrag captures.
// A single selection must contain one link from SABM to the closing UA.
func packet(line string) ([]byte, error) {
	if i := strings.LastIndex(line, "| HEX="); i >= 0 {
		line = line[i+len("| HEX="):]
	} else if parts := strings.Split(line, ","); len(parts) > 1 {
		if len(parts) != 11 || parts[2] != "TncFrag4" {
			return nil, errors.New("unbekanntes Capture-Format, bitte HEX-Export verwenden")
		}
		if (parts[7] != "2" && parts[7] != "3") || parts[8] != "1" {
			return nil, errors.New("kein bestätigtes AX.25 AFSK1200 im TncFrag4-Mitschnitt")
		}
		line = parts[6]
	}
	return hex.DecodeString(strings.Join(strings.Fields(line), ""))
}

type sequence struct {
	next, ack byte
	count     int
}

func (s *sequence) confirm(nr byte) error {
	if (nr-s.ack)&7 > (s.next-s.ack)&7 {
		return fmt.Errorf("N(R)=%d bestätigt unbekannte Daten", nr)
	}
	s.ack = nr
	return nil
}

func check(in io.Reader, out io.Writer) error {
	var link trace
	scan := bufio.NewScanner(in)
	for n := 1; scan.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(scan.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		raw, err := packet(line)
		if err == nil {
			err = link.observe(out, raw)
		}
		if err != nil {
			return fmt.Errorf("Zeile %d: %w", n, err)
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	if link.phase != finished {
		return errors.New("unvollständig: SABM → UA → Daten → DISC → UA erwartet")
	}
	for _, s := range link.data {
		if s.count == 0 || s.next != s.ack {
			return errors.New("bestätigte I-Frames in beiden Richtungen fehlen")
		}
	}
	if !link.rr {
		return errors.New("kein RR im Ausschnitt, N(R) kann auch im I-Frame stehen")
	}
	fmt.Fprintln(out, "OK · SABM, UA, I in beide Richtungen, RR, DISC, UA")
	return nil
}

const (
	start = iota
	waitUA
	connected
	waitClose
	finished
)

type trace struct {
	endpoints     [2]string
	data          [2]sequence
	phase, closer int
	rr            bool
}

func (t *trace) observe(out io.Writer, raw []byte) error {
	addr, err := ax25.DecodeAddressBlock(raw)
	if err != nil {
		return err
	}
	if len(addr.Path) != 0 || len(raw) <= addr.AddrLen || (raw[6]^raw[13])&0x80 == 0 {
		return errors.New("direkter AX.25-v2-Rahmen mit gültigen C/R-Bits erwartet")
	}
	src, dst := addr.Source.String(), addr.Dest.String()
	_, errSrc := ax25.ParseAddress(src)
	_, errDst := ax25.ParseAddress(dst)
	if src == dst || errSrc != nil || errDst != nil || addr.Source.Call == "" || addr.Dest.Call == "" {
		return errors.New("verschiedene Endpunkte erforderlich")
	}
	if t.phase == start {
		t.endpoints = [2]string{src, dst}
	}
	i := 0
	if src == t.endpoints[1] {
		i = 1
	}
	if src != t.endpoints[i] || dst != t.endpoints[1-i] {
		return errors.New("fremde Station oder SSID")
	}
	field := raw[addr.AddrLen:]
	c := field[0]
	name := ax25.ControlName(c)
	pf := c&0x10 != 0
	if name != "I" && len(field) != 1 {
		return errors.New("unerwartete Zusatzbytes, Rahmen ohne FCS verwenden")
	}
	fmt.Fprintf(out, "%s > %s  %s  %02X", src, dst, name, c)
	defer fmt.Fprintln(out)
	switch {
	case t.phase == start && name == "SABM" && addr.IsCommand && pf:
		t.phase = waitUA
	case t.phase == waitUA && name == "UA" && !addr.IsCommand && i == 1 && pf:
		t.phase = connected
	case t.phase == connected && (name == "I" || name == "RR"):
		nr := c >> 5
		if err := t.data[1-i].confirm(nr); err != nil {
			return err
		}
		if name == "I" {
			if !addr.IsCommand || len(field) < 3 || field[1] != 0xf0 {
				return errors.New("I-Frame mit PID F0 und Text erwartet")
			}
			ns := (c >> 1) & 7
			tx := &t.data[i]
			if tx.next != ns || (ns+1)&7 == tx.ack {
				return fmt.Errorf("N(S)=%d unerwartet, Mitschnitt auf Wiederholung oder Lücke prüfen", ns)
			}
			tx.next = (ns + 1) & 7
			tx.count++
			fmt.Fprintf(out, "  N(S)=%d PID=F0 %d Byte", ns, len(field)-2)
		} else {
			t.rr = true
		}
		fmt.Fprintf(out, "  N(R)=%d", nr)
	case t.phase == connected && name == "DISC" && addr.IsCommand && pf:
		t.phase, t.closer = waitClose, i
	case t.phase == waitClose && name == "UA" && !addr.IsCommand && pf && i != t.closer:
		t.phase = finished
	default:
		return fmt.Errorf("unerwartetes %s oder unpassende Richtung, C/R oder P/F", name)
	}
	return nil
}
