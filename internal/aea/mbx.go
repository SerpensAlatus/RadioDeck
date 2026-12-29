// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

package aea

import (
	"context"
	"errors"
	"fmt"
)

// Profile selects the owner of the AX.25 link layer. The zero value
// preserves the original RAWHDLC session and its initialization sequence.
type Profile string

const (
	RAWHDLC Profile = ""
	AX25MBX Profile = "ax25-mbx"
)

// MonitorSettings preserves the firmware's printable query conventions.
// Operating Manual: MONITOR (MN), MCON (MC), HEADERLN (HD), UNPROTO (UN).
type MonitorSettings struct {
	Monitor, Connected, HeaderLine, Unproto string
}

// Verify a provisioned device without changing HOST, MAILDROP or station
// settings. PK-232MBX Operating Manual, HOST, MAILDROP, RAWHDLC and XMITOK.
func (c *connection) verifyMBX(ctx context.Context) error {
	for _, check := range []struct{ command, want string }{
		{"OP", "PA"}, {"XO", "N"}, {"KI", "N"}, {"RW", "N"}, {"HO", HostSeparateMailDrop},
		{"TR", "N"}, {"HI", "N"}, {"BE", "E 0"},
	} {
		if err := c.expect(ctx, check.command, check.want); err != nil {
			return err
		}
	}
	mv, err := c.command(ctx, "MV", false)
	if err != nil {
		return err
	}
	if string(mv) != "Y" && string(mv) != "N" {
		return fmt.Errorf("aea: invalid MAILDROP value %x", mv)
	}
	if observe := c.session.cfg.OnMailDropEnabled; observe != nil {
		observe(string(mv) == "Y")
	}
	if observe := c.session.cfg.OnMonitorSettings; observe != nil {
		var m MonitorSettings
		for _, q := range []struct {
			cmd   string
			field *string
		}{
			{"MN", &m.Monitor}, {"MC", &m.Connected}, {"HD", &m.HeaderLine}, {"UN", &m.Unproto},
		} {
			v, err := c.command(ctx, q.cmd, false)
			if err != nil {
				return err
			}
			if len(v) == 0 {
				return fmt.Errorf("aea: empty %s reply", q.cmd)
			}
			for _, ch := range v {
				if ch < 0x20 || ch > 0x7e {
					return fmt.Errorf("aea: non-printable %s reply", q.cmd)
				}
			}
			*q.field = string(v)
		}
		observe(m)
	}
	return nil
}

// MailDropAction deliberately excludes message editing, sending and deletion.
// Operating Manual, MDCHECK (M1) and Packet MailDrop local commands.
type MailDropAction string

const (
	LoginMailDrop MailDropAction = "M1"
	// Operating Manual §§5.4.2 and 5.4 (LIST): native Host abbreviations.
	HostListMailDrop   MailDropAction = "L1"
	HostLogoutMailDrop MailDropAction = "B1"
	ListMailDrop       MailDropAction = "L\r"
	LogoutMailDrop     MailDropAction = "B\r"
)

// QueueMailDrop queues a local action only. The caller must confirm no active
// link before login and check each response before advancing.
func (s *Session) QueueMailDrop(action MailDropAction) error {
	if s.cfg.Profile != AX25MBX {
		return errors.New("aea: MailDrop requires AX25-MBX")
	}
	switch action {
	case LoginMailDrop, HostListMailDrop, HostLogoutMailDrop, ListMailDrop, LogoutMailDrop:
	default:
		return errors.New("aea: unsupported MailDrop action")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.local == nil {
		return ErrOffline
	}
	select {
	case s.local <- action:
		return nil
	default:
		return ErrBusy
	}
}

func (c *connection) localMail(ctx context.Context, action MailDropAction) error {
	if action == LoginMailDrop || action == HostListMailDrop || action == HostLogoutMailDrop {
		reply, err := c.command(ctx, string(action), false)
		if err != nil {
			return err
		}
		if len(reply) != 1 {
			return fmt.Errorf("%s unexpected status length %d", action, len(reply))
		}
		if reply[0] != 0 {
			// A rejected command (bench L1 $0B) leaves the host link usable for B1.
			if cb := c.session.cfg.OnLocalReject; cb != nil {
				cb(action, reply[0])
			} else {
				c.session.report(fmt.Errorf("aea: %s rejected ($%02X)", action, reply[0]))
			}
			return nil
		}
		if cb := c.session.cfg.OnLocalAck; cb != nil {
			cb(action)
		}
		return nil
	}
	// Do not infer completion from a data ACK. The application receives
	// the local dialog asynchronously on $70, including during GG polling.
	wire, err := EncodeHostBlock(Block{ControlMailDropTX, []byte(action)})
	if err != nil {
		return err
	}
	if err := c.transmit(ctx, wire, c.stats.Polled); err != nil {
		return err
	}
	if cb := c.session.cfg.OnLocalAck; cb != nil {
		cb(action)
	}
	return nil
}

func (c *connection) nativeBlock(b Block) {
	cfg := c.session.cfg
	switch b.Control {
	case ControlMonitor:
		c.stats.MonitorBlocks++
		if cfg.OnMonitor != nil {
			cfg.OnMonitor(b.Payload)
		}
	case ControlMailDropRX:
		c.stats.MailDropBlocks++
		if cfg.OnMailDrop != nil {
			cfg.OnMailDrop(b.Payload)
		}
	default:
		c.stats.OtherNativeBlocks++
		if cfg.OnNativeBlock != nil {
			cfg.OnNativeBlock(b)
		}
	}
}
