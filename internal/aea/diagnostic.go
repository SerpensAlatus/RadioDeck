package aea

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// DiagnosticPort adds bounded reads for switching formats on one open port.
type DiagnosticPort interface {
	Port
	SetReadDeadline(time.Time) error
}

type DiagnosticConfig struct {
	Listen     time.Duration
	OnFirmware func(Firmware)
	OnFrame    func([]byte)
	OnEvent    func(string)
}

type diagnostic struct {
	port    DiagnosticPort
	reader  *bufio.Reader
	decoder Decoder
}

const diagnosticTimeout = 2 * time.Second

// DiagnoseKISS starts with a confirmed KISS device, receives RAWHDLC, and
// requests return to KISS. The caller owns the port and isolates RF TX.
// The only transmitted bytes are serial mode and management commands.
func DiagnoseKISS(ctx context.Context, port DiagnosticPort, cfg DiagnosticConfig) (result error) {
	d := diagnostic{port: port, reader: bufio.NewReader(port)}
	event := func(message string) {
		if cfg.OnEvent != nil {
			cfg.OnEvent(message)
		}
	}
	// §4.7.4.6: KISS HOST OFF. Wait for the terminal boundary.
	if err := d.write(ctx, []byte{0xc0, 0xff, 0xc0}); err != nil {
		return fmt.Errorf("KISS exit delivery uncertain: %w", err)
	}
	if err := d.prompt(ctx); err != nil {
		return fmt.Errorf("KISS exit: terminal mode unconfirmed: %w", err)
	}
	event("Terminal prompt confirmed")
	mode := "terminal"
	defer func() {
		// Ctrl-C and receive timeout still allow a bounded rollback.
		restoreCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		switch mode {
		case "terminal", "host":
			if err := d.restore(restoreCtx, mode == "host"); err != nil {
				result = errors.Join(result, fmt.Errorf("KISS restoration uncertain: %w", err))
				return
			}
			event("KISS entry requested; verify with passive KISS reception")
		default:
			result = errors.Join(result, errors.New("mode uncertain; use the documented manual recovery path"))
		}
	}()
	if err := d.terminal(ctx, "KISS OFF"); err != nil {
		return err
	}
	mode = ""
	if err := d.write(ctx, []byte("HOST ON\r")); err != nil {
		return err
	}
	// §4.1.3 and §4.1.6: double SOH and GG establish framed operation.
	if err := d.write(ctx, []byte{soh}); err != nil {
		return err
	}
	probe, err := d.command(ctx, "GG")
	if err != nil {
		return fmt.Errorf("Host Mode probe: %w", err)
	}
	if string(probe) == "\x00" {
		mode = "host"
	}
	value, err := d.command(ctx, "OP")
	if err != nil {
		return fmt.Errorf("Host Mode confirmation: %w", err)
	}
	mode = "host"
	if string(value) != "PA" {
		return fmt.Errorf("OP reply %q; expected Packet mode", value)
	}
	for _, check := range []struct{ command, want string }{
		{"RW", "Y"}, {"KI", "N"}, {"CE", "T"},
		{"TR", "N"}, {"HI", "N"}, {"BE", "E 0"},
	} {
		value, err := d.command(ctx, check.command)
		if err != nil {
			return err
		}
		if !matchesSetting(check.command, value, check.want) {
			return fmt.Errorf("%s reply %q; expected %q", check.command, value, check.want)
		}
	}
	hp, err := d.command(ctx, "HP")
	if err != nil {
		return err
	}
	if string(hp) != "N" && string(hp) != "Y" {
		return fmt.Errorf("unexpected HPOLL reply %x", hp)
	}
	firmware, err := readFirmware(ctx, d.command)
	if err != nil {
		return err
	}
	if cfg.OnFirmware != nil {
		cfg.OnFirmware(firmware)
	}
	listen, cancel := context.WithTimeout(ctx, cfg.Listen)
	defer cancel()
	for listen.Err() == nil {
		var block *Block
		if string(hp) == "Y" {
			block, err = d.exchange(listen, "GG")
		} else {
			block, err = d.readBlock(listen, 200*time.Millisecond)
		}
		if err != nil {
			if end, ok := listen.Deadline(); listen.Err() != nil || (ok && !time.Now().Before(end)) {
				break
			}
			if string(hp) == "Y" || !errors.Is(err, os.ErrDeadlineExceeded) {
				return err
			}
		}
		if block != nil && block.Control == ControlRawRX && len(block.Payload) != 0 && cfg.OnFrame != nil {
			cfg.OnFrame(block.Payload)
		}
		if string(hp) == "Y" {
			select {
			case <-listen.Done():
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	return ctx.Err()
}

// RestoreKISS requests KISS entry from an independently confirmed mode.
// Success means the entry bytes were written; verify by passive reception.
func RestoreKISS(ctx context.Context, port DiagnosticPort, fromHost bool) error {
	d := diagnostic{port: port, reader: bufio.NewReader(port)}
	return d.restore(ctx, fromHost)
}

func (d *diagnostic) restore(ctx context.Context, fromHost bool) error {
	if fromHost {
		// §4.1.4: framed HO with the boolean argument N.
		wire, err := EncodeHostBlock(Block{ControlCommand, []byte("HON")})
		if err != nil {
			return err
		}
		if err := d.write(ctx, wire); err != nil {
			return err
		}
		if err := d.prompt(ctx); err != nil {
			return fmt.Errorf("Host Mode exit: %w", err)
		}
	}
	if err := d.terminal(ctx, "KISS ON"); err != nil {
		return err
	}
	// §4.7.1: enter HOST last with KISS selected.
	return d.write(ctx, []byte("HOST ON\r"))
}

func deadline(ctx context.Context, max time.Duration) time.Time {
	t := time.Now().Add(max)
	if end, ok := ctx.Deadline(); ok && end.Before(t) {
		return end
	}
	return t
}

func (d *diagnostic) write(ctx context.Context, wire []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.port.SetWriteDeadline(deadline(ctx, diagnosticTimeout)); err != nil {
		return err
	}
	for len(wire) != 0 {
		n, err := d.port.Write(wire)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		wire = wire[n:]
	}
	return nil
}

func (d *diagnostic) terminal(ctx context.Context, command string) error {
	_, err := d.terminalReply(ctx, command)
	return err
}

func (d *diagnostic) terminalReply(ctx context.Context, command string) ([]byte, error) {
	if err := d.write(ctx, []byte(command+"\r")); err != nil {
		return nil, err
	}
	return d.readPrompt(ctx, diagnosticTimeout)
}

func (d *diagnostic) prompt(ctx context.Context) error {
	_, err := d.readPrompt(ctx, diagnosticTimeout)
	return err
}

func (d *diagnostic) readPrompt(ctx context.Context, timeout time.Duration) ([]byte, error) {
	if err := d.port.SetReadDeadline(deadline(ctx, timeout)); err != nil {
		return nil, err
	}
	var text []byte
	for len(text) < 4096 && ctx.Err() == nil {
		b, err := d.reader.ReadByte()
		if err != nil {
			return text, fmt.Errorf("waiting for cmd: (received %q): %w", text, err)
		}
		text = append(text, b)
		if !bytes.HasSuffix(text, []byte("cmd:")) {
			continue
		}
		for _, line := range strings.FieldsFunc(string(text), func(r rune) bool { return r == '\r' || r == '\n' }) {
			if strings.HasPrefix(strings.TrimSpace(line), "?") {
				return text, fmt.Errorf("terminal rejected command: %q", line)
			}
		}
		return text, nil
	}
	if err := ctx.Err(); err != nil {
		return text, err
	}
	return text, errors.New("terminal prompt exceeded buffer")
}

func (d *diagnostic) readBlock(ctx context.Context, timeout time.Duration) (*Block, error) {
	if err := d.port.SetReadDeadline(deadline(ctx, timeout)); err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		b, err := d.reader.ReadByte()
		if err != nil {
			return nil, err
		}
		block, err := d.decoder.Push(b)
		if err != nil {
			continue // discard malformed blocks and retain synchronization
		}
		if block != nil {
			return block, nil
		}
	}
	return nil, ctx.Err()
}

func (d *diagnostic) command(ctx context.Context, command string) ([]byte, error) {
	block, err := d.exchange(ctx, command)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", command, err)
	}
	if block.Control == ControlCommand {
		return block.Payload[2:], nil
	}
	return nil, nil // GG returned queued traffic.
}

func (d *diagnostic) exchange(ctx context.Context, command string) (*Block, error) {
	ctx, cancel := context.WithTimeout(ctx, diagnosticTimeout)
	defer cancel()
	wire, err := EncodeHostBlock(Block{ControlCommand, []byte(command)})
	if err != nil {
		return nil, err
	}
	if err := d.write(ctx, wire); err != nil {
		return nil, err
	}
	for {
		b, err := d.readBlock(ctx, diagnosticTimeout)
		if err != nil {
			return nil, err
		}
		if b.Control == ControlCommand && len(b.Payload) >= 2 && string(b.Payload[:2]) == command[:2] {
			if command == "GG" && string(b.Payload[2:]) != "\x00" {
				return nil, fmt.Errorf("unexpected poll reply %x", b.Payload)
			}
			return b, nil
		}
		if command == "GG" && isPollBlock(b.Control) {
			return b, nil
		}
	}
}
