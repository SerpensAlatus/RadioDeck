// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

package aea

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestAutoBaudbenchFirmware(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	host, tnc := net.Pipe()
	defer host.Close()
	defer tnc.Close()
	tnc.SetDeadline(time.Now().Add(5 * time.Second))
	ready := make(chan Firmware, 1)
	frames := make(chan []byte, 1)
	ports := make(chan Port, 1)
	ports <- host
	session := NewSession(SessionConfig{
		AutoBaud: true,
		Open: func(ctx context.Context) (Port, error) {
			select {
			case p := <-ports:
				return p, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		OnReady:      func(f Firmware) { ready <- f },
		OnFrame:      func(f []byte) { frames <- f },
		PollInterval: 25 * time.Millisecond,
	})
	done := make(chan error, 1)
	go func() { done <- session.Run(ctx) }()

	for _, step := range []struct{ request, response string }{
		{"*", "\x00\r\nPK-232M is using default values.\r\n\x11AEA PK-232M Data Controller\r\nRelease 01.DEC.93\r\nVer. 7.0\r\ncmd:"},
		{"KISS\r", "KIss      $00\r\ncmd:"},
		{"XMITOK OFF\r", "XMITOk    now OFF\r\ncmd:"},
		{"XMITOK\r", "XMITOk    OFF\r\ncmd:"},
		{"OPMODE\r", "Opmode    PAcket\r\ncmd:"},
		{"EXPERT ON\r", "EXPert    now ON\r\ncmd:"},
		{"HID OFF\r", "HId       now OFF\r\ncmd:"},
		{"BEACON EVERY 0\r", "Beacon    now EVERY 0\r\ncmd:"},
		{"TRACE OFF\r", "TRACe     now OFF\r\ncmd:"},
		{"CONMODE TRANS\r", "CONMode   now TRANS\r\ncmd:"},
		{"RAWHDLC ON\r", "RAWhdlc   now ON\r\ncmd:"},
		{"HOST ON\r", ""},
		{"\x01\x01OGG\x17", "HOST ON\r\n\x01OGG\x00\x17"},
		{"\x01OOP\x17", "\x01OOPPA\x17"},
		{"\x01ORW\x17", "\x01ORWY\x17"},
		{"\x01OKI\x17", "\x01OKI$00\x17"},
		{"\x01OCE\x17", "\x01OCET\x17"},
		{"\x01OTR\x17", "\x01OTRN\x17"},
		{"\x01OHI\x17", "\x01OHIN\x17"},
		{"\x01OBE\x17", "\x01OBEE 0\x17"},
		{"\x01OXO\x17", "\x01OXON\x17"},
		{"\x01OHP\x17", "\x01OHPY\x17"},
		{"\x01OAE$0006\x17", "\x01OAE\x00\x17"},
		{"\x01OMM\x17", "\x01OMM$93\x17"},
		{"\x01OMM\x17", "\x01OMM$12\x17"},
		{"\x01OMM\x17", "\x01OMM$01\x17"},
	} {
		exchange(t, tnc, step.request, step.response)
	}
	if got := await(t, ready); got.String() != "93-12-01" {
		t.Fatalf("firmware = %s", got)
	}
	if err := session.Enqueue([]byte("transmission")); !errors.Is(err, ErrReceiveOnly) {
		t.Fatalf("receive-only session accepted TX: %v", err)
	}
	exchange(t, tnc, "\x01OGG\x17", "\x01?\x10\x01\x10\x17\x17")
	if got := await(t, frames); !bytes.Equal(got, []byte{1, 23}) {
		t.Fatalf("RX payload = %x", got)
	}
	cancel()
	if err := await(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAutoBaudStopsWhenKISSEnabled(t *testing.T) {
	host, tnc := net.Pipe()
	defer host.Close()
	defer tnc.Close()
	tnc.SetDeadline(time.Now().Add(4 * time.Second))
	result := make(chan error, 1)
	go func() { result <- bootstrapAutoBaud(context.Background(), host) }()
	exchange(t, tnc, "*", "AEA PK-232M\r\ncmd:")
	exchange(t, tnc, "KISS\r", "KIss      $01\r\ncmd:")
	if err := await(t, result); err == nil {
		t.Fatal("enabled KISS accepted")
	}
}

type shortReadDeadlinePort struct{ net.Conn }

func (p shortReadDeadlinePort) SetReadDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		deadline = time.Now().Add(25 * time.Millisecond)
	}
	return p.Conn.SetReadDeadline(deadline)
}

func TestAutoBaudBoundsSilentRetries(t *testing.T) {
	host, tnc := net.Pipe()
	defer host.Close()
	defer tnc.Close()
	tnc.SetDeadline(time.Now().Add(4 * time.Second))
	result := make(chan error, 1)
	go func() { result <- bootstrapAutoBaud(context.Background(), shortReadDeadlinePort{host}) }()
	for range 3 {
		exchange(t, tnc, "*", "")
	}
	if err := await(t, result); err == nil {
		t.Fatal("silent device accepted")
	}
}

func TestReceiveOnlySessionRejectsEnabledPTT(t *testing.T) {
	host, tnc := net.Pipe()
	defer host.Close()
	defer tnc.Close()
	tnc.SetDeadline(time.Now().Add(4 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fail := make(chan error, 1)
	session := NewSession(SessionConfig{
		RequirePTTInhibit: true,
		Open:              func(context.Context) (Port, error) { return host, nil },
		OnError: func(err error) {
			fail <- err
			cancel()
		},
	})
	done := make(chan error, 1)
	go func() { done <- session.Run(ctx) }()
	for _, step := range []struct{ request, reply string }{
		{"\x01\x01OGG\x17", "\x01OGG\x00\x17"},
		{"\x01OOP\x17", "\x01OOPPA\x17"},
		{"\x01ORW\x17", "\x01ORWY\x17"},
		{"\x01OKI\x17", "\x01OKI$00\x17"},
		{"\x01OCE\x17", "\x01OCET\x17"},
		{"\x01OTR\x17", "\x01OTRN\x17"},
		{"\x01OHI\x17", "\x01OHIN\x17"},
		{"\x01OBE\x17", "\x01OBEE 0\x17"},
		{"\x01OXO\x17", "\x01OXOY\x17"},
	} {
		exchange(t, tnc, step.request, step.reply)
	}
	if err := await(t, fail); !strings.Contains(err.Error(), "XO returned") {
		t.Fatalf("startup error = %v", err)
	}
	if session.Ready() {
		t.Fatal("session ready with PTT enabled")
	}
	if err := await(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
