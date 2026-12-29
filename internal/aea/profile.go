package aea

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// SwitchProfile accepts an already established Host Mode device. It changes
// only RAWHDLC, HPOLL and HOST, requires KISS and XMITOK already OFF, and
// stops without retry or rollback on an uncertain or unexpected response.
func SwitchProfile(ctx context.Context, port DiagnosticPort, target string) error {
	if target != "rawhdlc" && target != "native-ax25" {
		return errors.New("unknown profile")
	}
	d := &diagnostic{port: port, reader: bufio.NewReader(port)}
	host := func(cmd string) (string, error) {
		b, e := profileHost(ctx, d, ControlCommand, cmd, false)
		return string(b), e
	}
	query := func(cmd, want string) error {
		v, e := host(cmd)
		if e != nil {
			return e
		}
		if v != want && !(cmd == "KI" && want == "$00" && v == "N") {
			return fmt.Errorf("%s: received %q, expected %q", cmd, v, want)
		}
		return nil
	}
	if err := query("XO", "N"); err != nil {
		return fmt.Errorf("XMITOK must already be OFF: %w", err)
	}
	if err := query("KI", "$00"); err != nil {
		return err
	}
	if err := query("OP", "PA"); err != nil {
		return err
	}
	ho, err := host("HO")
	if err != nil {
		return err
	}
	rw, err := host("RW")
	if err != nil {
		return err
	}
	hp, err := host("HP")
	if err != nil {
		return err
	}
	if hp != "Y" && hp != "N" {
		return errors.New("unknown HPOLL setting")
	}
	if !((ho == "$01" && rw == "Y") || (ho == "$03" && rw == "N")) {
		return fmt.Errorf("unsupported initial profile HOST %s RAWHDLC %s", ho, rw)
	}
	// The native profile may have active links or unacknowledged packets.
	if ho == "$03" {
		for ch := 0; ch < 10; ch++ {
			v, e := profileHost(ctx, d, byte(0x40+ch), "CO", false)
			if e != nil {
				return fmt.Errorf("channel %d: %w", ch, e)
			}
			if !idleChannel(v) {
				return fmt.Errorf("channel %d is active or has outstanding packets", ch)
			}
		}
	}
	wantHO, wantRW := "$01", "Y"
	if target == "native-ax25" {
		wantHO, wantRW = "$03", "N"
	}
	if ho == wantHO && rw == wantRW && hp == "Y" {
		return nil
	}
	if err := leaveHost(ctx, d); err != nil {
		return err
	}
	return profileFinishTerminal(ctx, d, target)
}

func leaveHost(ctx context.Context, d *diagnostic) error {
	// The laboratory captures use HON, an unambiguous terminal prompt, then
	// terminal RAWHDLC/HPOLL and HOST. Do not retry failed steps.
	wire, e := EncodeHostBlock(Block{ControlCommand, []byte("HON")})
	if e != nil {
		return e
	}
	if e = d.write(ctx, wire); e != nil {
		return fmt.Errorf("HOST OFF delivery uncertain: %w", e)
	}
	if e = profileTransitionPrompt(ctx, d); e != nil {
		return fmt.Errorf("HOST OFF outcome uncertain: %w", e)
	}
	return nil
}

// ResumeProfileFromTerminal is for an operator-confirmed terminal-mode device.
// CTRL-X cancels the command line when CANLINE is set to the default $18.
func ResumeProfileFromTerminal(ctx context.Context, port DiagnosticPort, target string) error {
	if target != "rawhdlc" && target != "native-ax25" {
		return errors.New("unknown profile")
	}
	d := &diagnostic{port: port, reader: bufio.NewReader(port)}
	if err := d.write(ctx, []byte{0x18}); err != nil {
		return fmt.Errorf("terminal recovery write uncertain: %w", err)
	}
	if err := profileTransitionPrompt(ctx, d); err != nil {
		return fmt.Errorf("terminal prompt unconfirmed: %w", err)
	}
	return profileFinishTerminal(ctx, d, target)
}

func profileFinishTerminal(ctx context.Context, d *diagnostic, target string) error {
	wantHO, wantRW := "$01", "Y"
	if target == "native-ax25" {
		wantHO, wantRW = "$03", "N"
	}
	query := func(cmd, want string) error {
		v, e := profileHost(ctx, d, ControlCommand, cmd, false)
		if e != nil {
			return e
		}
		if string(v) != want && !(cmd == "KI" && want == "$00" && string(v) == "N") {
			return fmt.Errorf("%s: unexpected %x", cmd, v)
		}
		return nil
	}
	for _, q := range []struct{ cmd, want string }{{"HOST", "$00"}, {"XMITOK", "OFF"}, {"KISS", "$00"}, {"OPMODE", "PACKET"}, {"EXPERT", "ON"}} {
		if err := profileTerminalVerify(ctx, d, q.cmd, q.want); err != nil {
			return err
		}
	}
	rwText, err := profileTerminal(ctx, d, "RAWHDLC")
	if err != nil {
		return err
	}
	rw := ""
	switch rwText {
	case "RAWHDLC ON":
		rw = "Y"
	case "RAWHDLC OFF":
		rw = "N"
	default:
		return fmt.Errorf("RAWHDLC unexpected value %q", rwText)
	}
	hpText, err := profileTerminal(ctx, d, "HPOLL")
	if err != nil {
		return err
	}
	hp := ""
	switch hpText {
	case "HPOLL ON":
		hp = "Y"
	case "HPOLL OFF":
		hp = "N"
	default:
		return fmt.Errorf("HPOLL unexpected value %q", hpText)
	}
	status, err := profileTerminal(ctx, d, "CSTATUS")
	if err != nil {
		return err
	}
	if !allDisconnected(status) {
		return errors.New("CSTATUS did not confirm ten disconnected channels")
	}
	rawWord := "OFF"
	if wantRW == "Y" {
		rawWord = "ON"
	}
	if rw != wantRW {
		if _, err = profileTerminal(ctx, d, "RAWHDLC "+rawWord); err != nil {
			return err
		}
	}
	if err = profileTerminalVerify(ctx, d, "RAWHDLC", rawWord); err != nil {
		return err
	}
	if hp != "Y" {
		if _, err = profileTerminal(ctx, d, "HPOLL ON"); err != nil {
			return err
		}
	}
	if err = profileTerminalVerify(ctx, d, "HPOLL", "ON"); err != nil {
		return err
	}
	if err = profileTerminalVerify(ctx, d, "XMITOK", "OFF"); err != nil {
		return err
	}
	if err = d.write(ctx, []byte("HOST "+wantHO+"\r")); err != nil {
		return fmt.Errorf("HOST entry uncertain: %w", err)
	}
	if err = profileEntryQuiet(ctx, d); err != nil {
		return fmt.Errorf("HOST entry uncertain: %w", err)
	}
	// AEA §4.1.6 recovery probe; a queued response stops rather than discards it silently.
	if v, err := profileHost(ctx, d, ControlCommand, "GG", true); err != nil || string(v) != "\x00" {
		return fmt.Errorf("HOST probe not idle, state uncertain: %x %v", v, err)
	}
	for _, q := range []struct{ cmd, want string }{{"HO", wantHO}, {"RW", wantRW}, {"HP", "Y"}, {"KI", "$00"}, {"XO", "N"}, {"OP", "PA"}} {
		if err := query(q.cmd, q.want); err != nil {
			return fmt.Errorf("verification: %w", err)
		}
	}
	return nil
}

func profileHost(ctx context.Context, d *diagnostic, ctl byte, cmd string, recover bool) ([]byte, error) {
	wire, err := EncodeHostBlock(Block{ctl, []byte(cmd)})
	if err != nil {
		return nil, err
	}
	if recover {
		wire = append([]byte{1}, wire...)
	}
	if err = d.write(ctx, wire); err != nil {
		return nil, fmt.Errorf("%s write uncertain: %w", cmd, err)
	}
	if err = d.port.SetReadDeadline(deadline(ctx, diagnosticTimeout)); err != nil {
		return nil, err
	}
	var decoder Decoder
	for {
		v, e := d.reader.ReadByte()
		if e != nil {
			return nil, fmt.Errorf("%s response uncertain: %w", cmd, e)
		}
		if decoder.state == seekingHeader && v != soh {
			return nil, errors.New("unexpected unframed data")
		}
		b, e := decoder.Push(v)
		if e != nil {
			return nil, e
		}
		if b == nil {
			continue
		}
		expected := byte(ControlCommand)
		if ctl >= 0x40 && ctl <= 0x49 {
			expected = ctl
		}
		if b.Control != expected || len(b.Payload) < 2 || string(b.Payload[:2]) != cmd[:2] {
			return nil, fmt.Errorf("unexpected host block %02x", b.Control)
		}
		return b.Payload[2:], nil
	}
}
func profilePrompt(ctx context.Context, d *diagnostic) (string, error) {
	if err := d.port.SetReadDeadline(deadline(ctx, 6*time.Second)); err != nil {
		return "", err
	}
	var s []byte
	for len(s) < 4096 {
		b, e := d.reader.ReadByte()
		if e != nil {
			return "", e
		}
		if b == 0x11 {
			continue
		}
		if b != '\r' && b != '\n' && (b < 0x20 || b > 0x7e) {
			return "", errors.New("non-text terminal response")
		}
		s = append(s, b)
		if strings.HasSuffix(string(s), "cmd:") {
			text := string(s)
			if len(s) > 4 && s[len(s)-5] != '\r' && s[len(s)-5] != '\n' {
				continue
			}
			for _, line := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "?") {
					return "", errors.New("terminal rejected command")
				}
			}
			return text[:len(text)-4], nil
		}
	}
	return "", errors.New("terminal response too long")
}
func profileTerminal(ctx context.Context, d *diagnostic, cmd string) (string, error) {
	if err := d.write(ctx, []byte(cmd+"\r")); err != nil {
		return "", fmt.Errorf("%s write uncertain: %w", cmd, err)
	}
	s, err := profilePrompt(ctx, d)
	if err != nil {
		return "", fmt.Errorf("%s response uncertain: %w", cmd, err)
	}
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	var out []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) > 0 && strings.EqualFold(out[0], cmd) {
		out = out[1:]
	}
	return strings.ToUpper(strings.Join(strings.Fields(strings.Join(out, " ")), " ")), nil
}
func profileTerminalVerify(ctx context.Context, d *diagnostic, cmd, want string) error {
	v, e := profileTerminal(ctx, d, cmd)
	if e != nil {
		return e
	}
	if v != cmd+" "+want {
		return fmt.Errorf("%s unexpected value %q", cmd, v)
	}
	return nil
}

var channelStatus = regexp.MustCompile(`CH\.\s*([0-9])\s*-\s*(?:[IO]{1,2}\s+)?DISCONNECTED(?:\s|$)`)

func allDisconnected(s string) bool {
	matches := channelStatus.FindAllStringSubmatch(s, -1)
	if len(matches) != 10 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range matches {
		seen[m[1]] = true
	}
	return len(seen) == 10
}
func profileEntryQuiet(ctx context.Context, d *diagnostic) error {
	if e := d.port.SetReadDeadline(deadline(ctx, time.Second)); e != nil {
		return e
	}
	var buf []byte
	for len(buf) < 512 {
		b, e := d.reader.ReadByte()
		if e != nil {
			if errors.Is(e, os.ErrDeadlineExceeded) {
				break
			}
			return e
		}
		if b == 0x11 {
			continue
		}
		if b != '\r' && b != '\n' && (b < 0x20 || b > 0x7e) {
			return errors.New("unexpected binary data")
		}
		buf = append(buf, b)
	}
	s := strings.ToUpper(string(buf))
	if len(buf) >= 512 || strings.Contains(s, "?") || strings.Contains(s, "CMD:") {
		return errors.New("terminal did not enter host mode")
	}
	return nil
}

func idleChannel(v []byte) bool {
	if len(v) < 5 || v[0] != '0' || v[2] != '0' {
		return false
	}
	for _, b := range v[:5] {
		if b < 0x30 || b > 0x3f {
			return false
		}
	}
	return (v[1] == '0' || v[1] == '1') && (v[4] == '0' || v[4] == '1')
}

// profileTransitionPrompt ignores complete residual Host blocks and does not
// interpret prompt-like bytes inside their payload as a terminal prompt.
func profileTransitionPrompt(ctx context.Context, d *diagnostic) error {
	if err := d.port.SetReadDeadline(deadline(ctx, 6*time.Second)); err != nil {
		return err
	}
	inBlock, escaped := false, false
	line := ""
	valid := true
	for n := 0; n < 8192; n++ {
		b, err := d.reader.ReadByte()
		if err != nil {
			return err
		}
		if inBlock {
			if escaped {
				escaped = false
				continue
			}
			if b == dle {
				escaped = true
				continue
			}
			if b == etb {
				inBlock = false
				line = ""
				valid = true
			}
			continue
		}
		if b == soh {
			inBlock = true
			escaped = false
			line = ""
			valid = true
			continue
		}
		if b == 0x11 {
			continue
		}
		if b == '\r' || b == '\n' {
			line = ""
			valid = true
			continue
		}
		if b < 0x20 || b > 0x7e {
			line = ""
			valid = false
			continue
		}
		if !valid {
			continue
		}
		line += string(b)
		if len(line) > 256 {
			valid = false
			line = ""
			continue
		}
		if line == "cmd:" {
			return nil
		}
	}
	return errors.New("transition response exceeds limit")
}

// PrepareRawToNativeRX is for a known RAWHDLC host with its RF path disabled.
// Keep the exclusive file descriptor and buffered reader across the transition.
func PrepareRawToNativeRX(ctx context.Context, port DiagnosticPort, report func(string)) error {
	d := &diagnostic{port: port, reader: bufio.NewReader(port)}
	query := func(key string, expected ...string) (string, error) {
		v, err := profileHost(ctx, d, ControlCommand, key, false)
		if err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		for _, want := range expected {
			if string(v) == want {
				return want, nil
			}
		}
		return "", fmt.Errorf("%s: unerwartete Antwort %q", key, v)
	}
	v, err := query("XO", "Y", "N")
	if err != nil {
		return err
	}
	if v == "Y" {
		report("XMITOK ON vorgefunden, sperre Sender")
		if _, err := query("XON", "\x00"); err != nil {
			return err
		}
	}
	if _, err := query("XO", "N"); err != nil {
		return fmt.Errorf("XMITOK OFF nicht bestätigt: %w", err)
	}
	report("XMITOK OFF im HOST zurückgelesen")
	if _, err := query("KI", "$00", "N"); err != nil {
		return err
	}
	for _, q := range [][2]string{{"OP", "PA"}, {"HO", "$01"}, {"RW", "Y"}, {"HP", "Y"}, {"HB", "1200"}} {
		if _, err := query(q[0], q[1]); err != nil {
			return err
		}
	}
	report("HOST $01, RAWHDLC ON, HBAUD 1200 bestätigt")
	if err := leaveHost(ctx, d); err != nil {
		return err
	}
	if err := prepareTerminalRX(ctx, d, report); err != nil {
		return err
	}
	if _, err := query("HB", "1200"); err != nil {
		return err
	}
	_, err = query("XO", "N")
	return err
}

// PrepareNativeRX is only for a known, idle terminal command prompt. Do not
// try it as a fallback after a failed binary exchange. A radio in standalone
// may still have its transmitter enabled, even if the serial port is free.
func PrepareNativeRX(ctx context.Context, port DiagnosticPort, report func(string)) error {
	d := &diagnostic{port: port, reader: bufio.NewReader(port)}
	return prepareTerminalRX(ctx, d, report)
}

func prepareTerminalRX(ctx context.Context, d *diagnostic, report func(string)) error {
	if err := profileTerminalVerify(ctx, d, "HOST", "$00"); err != nil {
		return fmt.Errorf("Terminalmodus nicht bestätigt: %w", err)
	}
	before, err := profileTerminal(ctx, d, "XMITOK")
	if err != nil {
		return err
	}
	if before == "XMITOK ON" || before == "XMITOK OFF" {
		report("Terminal HOST $00, bisher " + before)
	}
	switch before {
	case "XMITOK ON":
		if _, err := profileTerminal(ctx, d, "XMITOK OFF"); err != nil {
			return err
		}
	case "XMITOK OFF":
	default:
		return fmt.Errorf("XMITOK unbekannt: %q", before)
	}
	if err := profileTerminalVerify(ctx, d, "XMITOK", "OFF"); err != nil {
		return fmt.Errorf("Sendesperre nicht bestätigt: %w", err)
	}
	report("XMITOK OFF zurückgelesen")
	if err := profileTerminalVerify(ctx, d, "OPMODE", "PACKET"); err != nil {
		return err
	}
	// Disable autonomous traffic before entering HOST. No mailbox, data,
	// CONNECT or DISCONNECT commands, including on failure.
	for _, setting := range []struct{ key, want string }{
		{"BEACON", "EVERY 0"}, {"HID", "OFF"}, {"RELINK", "OFF"},
		{"CFROM", "NONE"}, {"DFROM", "NONE"},
	} {
		if err := terminalRXSetting(ctx, d, setting.key, setting.want); err != nil {
			return err
		}
		report(setting.key + " " + setting.want + " bestätigt")
	}
	if err := profileFinishTerminal(ctx, d, "native-ax25"); err != nil {
		return err
	}
	for ch := 0; ch < 10; ch++ {
		v, err := profileHost(ctx, d, byte(0x40+ch), "CO", false)
		if err != nil {
			return err
		}
		if !idleChannel(v) || v[4] != '0' {
			return fmt.Errorf("Kanal %d nicht frei, offene Pakete oder CONPERM aktiv", ch)
		}
	}
	report("HOST $03, zehn freie Kanäle ohne CONPERM oder offene Pakete")
	return nil
}

// Only accept the expected command name followed by an unambiguous value.
// Firmware 7 also prints the beacon interval in seconds.
func terminalRXSetting(ctx context.Context, d *diagnostic, key, want string) error {
	query := func() (string, error) {
		line, err := profileTerminal(ctx, d, key)
		if err != nil {
			return "", err
		}
		value, ok := strings.CutPrefix(line, key+" ")
		if !ok || value == "" {
			return "", fmt.Errorf("%s nicht eindeutig", key)
		}
		if key == "BEACON" && value == "EVERY 0 (00 SEC.)" {
			value = "EVERY 0"
		}
		return value, nil
	}
	value, err := query()
	if err != nil || value == want {
		return err
	}
	switch key {
	case "BEACON":
		if !beaconInterval.MatchString(value) {
			return errors.New("BEACON unbekannt")
		}
	case "HID", "RELINK":
		if value != "ON" {
			return fmt.Errorf("%s unbekannt", key)
		}
	case "CFROM", "DFROM":
		if value != "ALL" {
			return fmt.Errorf("%s hat eine individuelle Filterliste oder einen unbekannten Wert, Abbruch", key)
		}
	default:
		return errors.New("unbekannter RX-Parameter")
	}
	if _, err := profileTerminal(ctx, d, key+" "+want); err != nil {
		return err
	}
	value, err = query()
	if err != nil {
		return err
	}
	if value != want {
		return fmt.Errorf("%s %s nicht bestätigt", key, want)
	}
	return nil
}

var beaconInterval = regexp.MustCompile(`^(EVERY|AFTER) [0-9]{1,3}( \([0-9]+ SEC\.\))?$`)
