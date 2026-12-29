// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

package aea

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// bootstrapAutoBaud provisions receive-only RAWHDLC on a device known to
// be at its power-on AUTOBAUD prompt. AEA §4.6 and the operating manual
// describe the terminal setup. Bench tests validated the sequence on firmware 7.0.
func bootstrapAutoBaud(ctx context.Context, port DiagnosticPort) error {
	d := diagnostic{port: port, reader: bufio.NewReader(port)}
	if err := d.autoBaud(ctx); err != nil {
		return err
	}
	kiss, err := d.terminalReply(ctx, "KISS")
	if err != nil {
		return err
	}
	if !terminalSetting(kiss, "KISS", "OFF") && !terminalSetting(kiss, "KISS", "$00") {
		return fmt.Errorf("KISS is not confirmed disabled: %q", kiss)
	}

	if err := d.terminal(ctx, "XMITOK OFF"); err != nil {
		return err
	}
	inhibit, err := d.terminalReply(ctx, "XMITOK")
	if err != nil {
		return err
	}
	if !terminalSetting(inhibit, "XMITOK", "OFF") {
		return fmt.Errorf("PTT inhibit is not confirmed: %q", inhibit)
	}

	mode, err := d.terminalReply(ctx, "OPMODE")
	if err != nil {
		return err
	}
	if !terminalSetting(mode, "OPMODE", "PACKET") {
		if err := d.terminal(ctx, "PACKET"); err != nil {
			return err
		}
	}
	for _, command := range []string{
		"EXPERT ON", "HID OFF", "BEACON EVERY 0", "TRACE OFF",
		"CONMODE TRANS", "RAWHDLC ON",
	} {
		if err := d.terminal(ctx, command); err != nil {
			return fmt.Errorf("%s: %w", command, err)
		}
	}
	if err := d.write(ctx, []byte("HOST ON\r")); err != nil {
		return err
	}
	// Allow this firmware to switch parsers before the framed recovery probe.
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return port.SetReadDeadline(time.Time{})
	}
}

// autoBaud sends the documented asterisk without a carriage return. A
// partial reply stops retries because the device may have left AUTOBAUD.
func (d *diagnostic) autoBaud(ctx context.Context) error {
	for range 3 {
		if err := d.write(ctx, []byte{'*'}); err != nil {
			return err
		}
		banner, err := d.readPrompt(ctx, 4*time.Second)
		if err == nil {
			upper := bytes.ToUpper(banner)
			if bytes.Contains(upper, []byte("AEA PK-232")) {
				return nil
			}
			return fmt.Errorf("unexpected AUTOBAUD banner: %q", banner)
		}
		if len(banner) != 0 || ctx.Err() != nil || !errors.Is(err, os.ErrDeadlineExceeded) {
			return err
		}
	}
	return errors.New("no response to three AUTOBAUD attempts")
}

func terminalSetting(reply []byte, name, value string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(string(reply), "\r", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], name) && strings.EqualFold(fields[1], value) {
			return true
		}
	}
	return false
}
