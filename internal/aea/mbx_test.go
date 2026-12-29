// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

package aea

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// In-memory peer for synthetic dialogs and the captured bench handshake.
func mbxPeer(t *testing.T, cfg SessionConfig) (*Session, net.Conn, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	host, peer := net.Pipe()
	peer.SetDeadline(time.Now().Add(4 * time.Second))
	cfg.Open = func(context.Context) (Port, error) { return shortPort{host}, nil }
	cfg.SingleConnection = true
	cfg.Profile = AX25MBX
	cfg.HealthInterval = time.Hour
	cfg.PollInterval = 20 * time.Millisecond
	s := NewSession(cfg)
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); peer.Close(); await(t, done) })
	return s, peer, done
}

func mbxHandshake(t *testing.T, p net.Conn, host, poll string) {
	t.Helper()
	mbxHandshakeReply(t, p, host, poll, "\x01OGG\x00\x17")
}

func mbxHandshakeReply(t *testing.T, p net.Conn, host, poll, reply string) {
	t.Helper()
	exchange(t, p, "\x01\x01OGG\x17", reply)
	for _, v := range []string{"OPPA", "XON", "KI$00", "RWN", "HO" + host, "TRN", "HIN", "BEE 0", "MVY", "HP" + poll, "AE\x00", "MM$93", "MM$12", "MM$01"} {
		cmd := v[:2]
		if cmd == "AE" {
			cmd = "AE$0006"
		}
		exchange(t, p, "\x01O"+cmd+"\x17", "\x01O"+v+"\x17")
		if cmd == "HO" && host != "$03" {
			return
		}
	}
}

func TestMBXPolledIsolation(t *testing.T) {
	blocks := make(chan Block, 5)
	enabled := make(chan bool, 1)
	s, p, _ := mbxPeer(t, SessionConfig{
		OnMailDropEnabled: func(v bool) { enabled <- v },
		OnFrame:           func(b []byte) { blocks <- Block{0, b} },
		OnMonitor:         func(b []byte) { blocks <- Block{ControlMonitor, b} },
		OnMailDrop:        func(b []byte) { blocks <- Block{ControlMailDropRX, b} },
		OnNativeBlock:     func(b Block) { blocks <- b },
	})
	mbxHandshake(t, p, "$03", "Y")
	if !await(t, enabled) || !errors.Is(s.Enqueue([]byte("forbidden")), ErrReceiveOnly) {
		t.Fatal("unsafe profile")
	}
	for _, v := range []struct {
		wire string
		ctl  byte
		data string
	}{
		{"\x01pA\x10\x01\x10\x10\x10\x17\x17", 0x70, "A\x01\x10\x17"},
		{"\x01?WX1AAA>APRS: >test\x17", 0x3f, "WX1AAA>APRS: >test"},
		{"\x01/echo\x17", 0x2f, "echo"},
		{"\x011connected\x17", 0x31, "connected"},
	} {
		exchange(t, p, "\x01OGG\x17", v.wire)
		if got := await(t, blocks); got.Control != v.ctl || string(got.Payload) != v.data {
			t.Fatalf("misrouted %x", got)
		}
	}
}
func TestLocalMailDrop(t *testing.T) {
	ready := make(chan Firmware, 1)
	mail := make(chan []byte, 3)
	s, p, _ := mbxPeer(t, SessionConfig{OnReady: func(f Firmware) { ready <- f }, OnMailDrop: func(b []byte) { mail <- b }})
	mbxHandshake(t, p, "$03", "N")
	await(t, ready)
	if s.QueueMailDrop("K 1\r") == nil {
		t.Fatal("unsafe action")
	}
	for _, step := range []struct {
		action      MailDropAction
		wire, reply string
	}{
		{LoginMailDrop, "\x01OM1\x17", "\x01OM1\x00\x17"},
		{ListMailDrop, "\x01\x60L\r\x17", ""},
		{LogoutMailDrop, "\x01\x60B\r\x17", ""},
	} {
		if err := s.QueueMailDrop(step.action); err != nil {
			t.Fatal(err)
		}
		reply := step.reply + "\x01plocal\x17"
		if step.action != LoginMailDrop {
			reply += "\x01_XX\x00\x17"
		}
		exchange(t, p, step.wire, reply)
		if string(await(t, mail)) != "local" {
			t.Fatal("missing local reply")
		}
	}
}
func TestRejectUnsafeMBX(t *testing.T) {
	s, p, done := mbxPeer(t, SessionConfig{})
	mbxHandshake(t, p, "$01", "N")
	if await(t, done) == nil || s.Ready() {
		t.Fatal("accepted shared data control")
	}
	for _, cfg := range []SessionConfig{{Profile: "other"}, {Profile: AX25MBX, AutoBaud: true}} {
		cfg.Open = func(context.Context) (Port, error) { t.Fatal("opened"); return nil, nil }
		if NewSession(cfg).Run(context.Background()) == nil {
			t.Fatal("accepted invalid profile")
		}
	}
}

func TestMonitorQueriesAndUIFixture(t *testing.T) {
	settings := make(chan MonitorSettings, 1)
	s, p, _ := mbxPeer(t, SessionConfig{OnMonitorSettings: func(m MonitorSettings) { settings <- m }})
	exchange(t, p, "\x01\x01OGG\x17", "\x01OGG\x00\x17")
	for _, v := range []string{"OPPA", "XON", "KI$00", "RWN", "HO$03", "TRN", "HIN", "BEE 0", "MVN", "MN1", "MC0", "HDN", "UNAPRS VIA WIDE1-1"} {
		exchange(t, p, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if got := await(t, settings); got != (MonitorSettings{"1", "0", "N", "APRS VIA WIDE1-1"}) {
		t.Fatal(got)
	}
	// Technical Reference §4.2 and Operating Manual UNPROTO. Candidate
	// disconnected channel 0 carries information only. Never submit to a port.
	wire, err := EncodeHostBlock(Block{0x20, []byte(">test")})
	if err != nil || string(wire) != "\x01\x20>test\x17" {
		t.Fatalf("fixture %x %v", wire, err)
	}
	if !errors.Is(s.Enqueue([]byte(">test")), ErrReceiveOnly) {
		t.Fatal("unsafe UI submission")
	}
}

func TestMailDropDuringResync(t *testing.T) {
	for _, host := range []string{"$01", "$03"} {
		t.Run(host, func(t *testing.T) {
			events := make(chan string, 2)
			_, p, done := mbxPeer(t, SessionConfig{
				OnReady:    func(Firmware) { events <- "ready" },
				OnMailDrop: func(b []byte) { events <- string(b) },
			})
			mbxHandshakeReply(t, p, host, "N", "\x01pcmd: local\x17")
			if host == "$01" {
				if await(t, done) == nil || len(events) != 0 {
					t.Fatal("unverified mailbox delivery")
				}
				return
			}
			if await(t, events) != "ready" || await(t, events) != "cmd: local" {
				t.Fatal("lost or premature mail")
			}
		})
	}
}

// bench, 2026-12-20. Original bytes through the first regular poll,
// with serial read fragments merged per exchange. No MailDrop login.
func TestBenchHost03Capture(t *testing.T) {
	settings := make(chan MonitorSettings, 1)
	ready := make(chan Firmware, 1)
	enabled := make(chan bool, 1)
	s, p, _ := mbxPeer(t, SessionConfig{
		OnMonitorSettings: func(m MonitorSettings) { settings <- m },
		OnMailDropEnabled: func(v bool) { enabled <- v },
		OnReady:           func(f Firmware) { ready <- f },
	})
	for _, step := range []struct{ request, reply string }{
		{"\x01\x01OGG\x17", "\x01OGG\x00\x17"},
		{"\x01OOP\x17", "\x01OOPPA\x17"},
		{"\x01OXO\x17", "\x01OXON\x17"},
		{"\x01OKI\x17", "\x01OKI$00\x17"},
		{"\x01ORW\x17", "\x01ORWN\x17"},
		{"\x01OHO\x17", "\x01OHO$03\x17"},
		{"\x01OTR\x17", "\x01OTRN\x17"},
		{"\x01OHI\x17", "\x01OHIN\x17"},
		{"\x01OBE\x17", "\x01OBEE 0\x17"},
		{"\x01OMV\x17", "\x01OMVN\x17"},
		{"\x01OMN\x17", "\x01OMN4\x17"},
		{"\x01OMC\x17", "\x01OMC0\x17"},
		{"\x01OHD\x17", "\x01OHDY\x17"},
		{"\x01OUN\x17", "\x01OUNCQ\x17"},
		{"\x01OHP\x17", "\x01OHPY\x17"},
		{"\x01OAE$0006\x17", "\x01OAE\x00\x17"},
		{"\x01OMM\x17", "\x01OMM$93\x17"},
		{"\x01OMM\x17", "\x01OMM$12\x17"},
		{"\x01OMM\x17", "\x01OMM$01\x17"},
		{"\x01OGG\x17", "\x01OGG\x00\x17"},
	} {
		exchange(t, p, step.request, step.reply)
	}
	if f := await(t, ready); f.String() != "93-12-01" || s.State() != Polling || await(t, enabled) {
		t.Fatalf("unexpected firmware or mode: %s %s", f, s.State())
	}
	if m := await(t, settings); m != (MonitorSettings{"4", "0", "Y", "CQ"}) {
		t.Fatal(m)
	}
}

// bench 2026-12-21, confirm.hex. Idle polls between commands omitted.
// The handshake is simulated. No synthetic $70 is inserted in this trace.
func TestBenchMailDropCapture(t *testing.T) {
	ready := make(chan Firmware, 1)
	ack := make(chan MailDropAction, 4)
	rejected := make(chan byte, 1)
	s, p, _ := mbxPeer(t, SessionConfig{
		OnReady:    func(f Firmware) { ready <- f },
		OnLocalAck: func(a MailDropAction) { ack <- a },
		OnLocalReject: func(a MailDropAction, b byte) {
			if a != HostListMailDrop {
				t.Errorf("unexpected rejection %s", a)
			}
			rejected <- b
		},
		OnMailDrop: func([]byte) { t.Error("status dispatched as mail") },
	})
	mbxHandshake(t, p, "$03", "Y")
	await(t, ready)
	for _, step := range []struct {
		a      MailDropAction
		tx, rx string
	}{
		{LoginMailDrop, "\x01OM1\x17", "\x01OM1\x00\x17"},
		{HostListMailDrop, "\x01OL1\x17", "\x01OL1\x0b\x17"},
		{ListMailDrop, "\x01\x60L\r\x17", ""},
		{HostLogoutMailDrop, "\x01OB1\x17", "\x01OB1\x00\x17"},
	} {
		if err := s.QueueMailDrop(step.a); err != nil {
			t.Fatal(err)
		}
		exchange(t, p, step.tx, step.rx)
		if step.a == ListMailDrop {
			exchange(t, p, "\x01OGG\x17", "\x01_XX\x00\x17")
		}
		if step.a == HostListMailDrop {
			if await(t, rejected) != 0x0b {
				t.Fatal("lost L1 status")
			}
		} else if got := await(t, ack); got != step.a {
			t.Fatalf("unexpected ack %q", got)
		}
		exchange(t, p, "\x01OGG\x17", "\x01OGG\x00\x17")
	}
}
