package nativeax25

import (
	"context"
	"errors"
	"io"
	"net"
	"radiodeck/internal/aea"
	"strings"
	"testing"
	"time"
)

func exchange(t *testing.T, p net.Conn, want, reply string) {
	t.Helper()
	p.SetDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, len(want))
	if _, e := io.ReadFull(p, b); e != nil || string(b) != want {
		t.Fatalf("got %x %v, want %x", b, e, want)
	}
	if reply != "" {
		if _, e := io.WriteString(p, reply); e != nil {
			t.Fatal(e)
		}
	}
}
func TestInitializeCorrectsMissingMYCALL(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, MYCALL: "N0CALL", Timeout: time.Second}), p: host, events: ev}
	done := make(chan error, 1)
	go func() { done <- c.initializeStation(ctx) }()
	exchange(t, peer, "\x01OML\x17", "\x01OML\x17")
	for n := 0; n < 10; n++ {
		ctl := string([]byte{byte(0x40 + n)})
		exchange(t, peer, "\x01"+ctl+"CO\x17", "\x01"+ctl+"CO00000\x17")
	}
	exchange(t, peer, "\x01OMLN0CALL\x17", "\x01OML\x00\x17")
	exchange(t, peer, "\x01OML\x17", "\x01OMLN0CALL\x17")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if c.mode != "rx" {
		t.Fatal(c.mode)
	}
}
func TestInitializeDoesNotRewriteMatchingMYCALL(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev}
	done := make(chan error, 1)
	go func() { done <- c.initializeStation(ctx) }()
	exchange(t, peer, "\x01OML\x17", "\x01OMLn0call\x17")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestArmRefusedForActiveChannel(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev, mode: "rx"}
	done := make(chan error, 1)
	go func() { done <- c.switchMode(ctx, "tx:confirm") }()
	exchange(t, peer, "\x01@CO\x17", "\x01@CO41000TEST\x17")
	if err := <-done; err == nil || !strings.Contains(err.Error(), "belegt") {
		t.Fatal(err)
	}
	if c.mode != "rx" {
		t.Fatal(c.mode)
	}
}
func TestSendRefusesDisconnected(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev, ready: true, mode: "tx"}
	result := make(chan error, 1)
	go func() { result <- c.perform(ctx, action{ctx, 3, "send", "test", nil}) }()
	exchange(t, peer, "\x01CCO\x17", "\x01CCO00000\x17")
	if err := <-result; err == nil || !strings.Contains(err.Error(), "nicht verbunden") {
		t.Fatal(err)
	}
}
func TestErrorCodeMYCALL(t *testing.T) {
	if err := commandError([]byte{0x0a}); err == nil || !strings.Contains(err.Error(), "MYCALL fehlt") {
		t.Fatal(err)
	}
}
func TestSessionIsOfflineWithoutPort(t *testing.T) {
	s := New(Config{})
	if err := s.Action(context.Background(), 0, "send", "test"); err == nil || err == aea.ErrBusy {
		t.Fatal(err)
	}
}

func TestARMChecksIdleAndVerifiesXMITOK(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev, mode: "rx"}
	if err := c.switchMode(ctx, "tx"); err != ErrConfirmationRequired {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.switchMode(ctx, "tx:confirm") }()
	idleChannels(t, peer)
	exchange(t, peer, "\x01OXO\x17", "\x01OXON\x17")
	exchange(t, peer, "\x01OXOY\x17", "\x01OXO\x00\x17")
	exchange(t, peer, "\x01OXO\x17", "\x01OXOY\x17")
	if err := <-done; err != nil || c.mode != "tx" {
		t.Fatal(err, c.mode)
	}
}
func TestDisarmWithoutIdleCheck(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev, mode: "tx"}
	done := make(chan error, 1)
	go func() { done <- c.switchMode(ctx, "rx") }()
	exchange(t, peer, "\x01OXO\x17", "\x01OXOY\x17")
	exchange(t, peer, "\x01OXON\x17", "\x01OXO\x00\x17")
	exchange(t, peer, "\x01OXO\x17", "\x01OXON\x17")
	if err := <-done; err != nil || c.mode != "rx" {
		t.Fatal(err, c.mode)
	}
}
func TestStandaloneSignalsReleaseAfterConfirmation(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev, mode: "tx"}
	done := make(chan error, 1)
	if err := c.switchMode(ctx, "standalone"); err != ErrConfirmationRequired {
		t.Fatal(err)
	}
	go func() { done <- c.switchMode(ctx, "standalone:confirm") }()
	idleChannels(t, peer)
	exchange(t, peer, "\x01OXO\x17", "\x01OXOY\x17")
	if err := <-done; err != nil || !c.release {
		t.Fatal(err)
	}
}

func TestNativeDialogAndDataAcknowledgement(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan Event, 64)
	s := New(Config{Open: func(context.Context) (aea.Port, error) { return host, nil }, AllowTX: true, Poll: time.Hour, Timeout: time.Second, Event: func(e Event) { events <- e }})
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for _, v := range []string{"OPPA", "KI$00", "RWN", "HO$03", "XON", "HPY", "MLN0CALL", "MN4"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if e := <-events; e.Kind != "ready" {
		t.Fatal(e)
	}
	if e := <-events; e.Kind != "tnc_mode" || e.Text != "rx" {
		t.Fatal(e)
	}
	call := func(kind, text string) <-chan error {
		ch := make(chan error, 1)
		go func() { ch <- s.Action(ctx, 2, kind, text) }()
		return ch
	}
	pending := call("tnc-mode", "tx:confirm")
	idleChannels(t, peer)
	exchange(t, peer, "\x01OXO\x17", "\x01OXON\x17")
	exchange(t, peer, "\x01OXOY\x17", "\x01OXO\x00\x17")
	exchange(t, peer, "\x01OXO\x17", "\x01OXOY\x17")
	if err := <-pending; err != nil {
		t.Fatal(err)
	}
	pending = call("connect", "N0CALL-1 via DB0XYZ-2")
	exchange(t, peer, "\x01BCO\x17", "\x01BCO00000\x17")
	exchange(t, peer, "\x01BCON0CALL-1 VIA DB0XYZ-2\x17", "\x01OCO\x00\x17")
	exchange(t, peer, "\x01BCO\x17", "\x01BCO10000N0CALL-1\x17")
	if err := <-pending; err != nil {
		t.Fatal(err)
	}
	pending = call("send", "hallo")
	exchange(t, peer, "\x01BCO\x17", "\x01BCO41000N0CALL-1\x17")
	exchange(t, peer, "\x01\x22hallo\x17", "")
	exchange(t, peer, "\x01OGG\x17", "\x01_XX\x00\x17")
	if err := <-pending; err != nil {
		t.Fatal(err)
	}
	pending = call("disconnect", "")
	exchange(t, peer, "\x01BCO\x17", "\x01BCO41000N0CALL-1\x17")
	exchange(t, peer, "\x01BDI\x17", "\x01ODI\x00\x17")
	exchange(t, peer, "\x01BCO\x17", "\x01BCO00000\x17")
	if err := <-pending; err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("not stopped")
	}
	found := false
	for len(events) > 0 {
		e := <-events
		if e.Kind == "accepted" && strings.Contains(e.Text, "zur Übertragung angenommen") && strings.Contains(e.Text, "Zustellung noch nicht geprüft") {
			found = true
		}
	}
	if !found {
		t.Fatal("missing TNC acknowledgement distinction")
	}
}
func TestUnacknowledgedDataIsUncertain(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: 80 * time.Millisecond, Poll: time.Millisecond}), p: host, events: ev, ready: true, mode: "tx"}
	result := make(chan error, 1)
	go func() { result <- c.perform(ctx, action{ctx, 1, "send", "abc", nil}) }()
	exchange(t, peer, "\x01ACO\x17", "\x01ACO41000TEST\x17")
	exchange(t, peer, "\x01\x21abc\x17", "")
	exchange(t, peer, "\x01OGG\x17", "\x01OGG\x00\x17")
	if err := <-result; err == nil {
		t.Fatal("missing timeout")
	} else if _, ok := err.(uncertain); !ok {
		t.Fatalf("should be uncertain: %v", err)
	}
}
func TestInvalidPath(t *testing.T) {
	for _, v := range []string{"N0CALL VIA BAD!", "N0CALL-16", "N0CALL\rDI", ""} {
		if _, err := path(v); err == nil {
			t.Fatalf("accepted %q", v)
		}
	}
}

func TestInitializeEnablesHPOLLOnlyIfNeeded(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev}
	done := make(chan error, 1)
	go func() { done <- c.ensureHPoll(ctx) }()
	exchange(t, peer, "\x01OHP\x17", "\x01OHPN\x17")
	exchange(t, peer, "\x01OHPY\x17", "\x01OHP\x00\x17")
	exchange(t, peer, "\x01OHP\x17", "\x01OHPY\x17")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWrongRawProfileIsReportedAsProfileMismatch(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s := New(Config{Open: func(context.Context) (aea.Port, error) { return host, nil }, AllowTX: true, Timeout: time.Second})
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for _, v := range []string{"OPPA", "KI$00", "RWY"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-done; !errors.Is(err, ErrProfileMismatch) {
		t.Fatal(err)
	}
}

func TestConnectReturnsFriendlyNeedMYCALL(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ev := make(chan incoming, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader(ctx, host, ev)
	c := conn{s: New(Config{AllowTX: true, Timeout: time.Second}), p: host, events: ev, ready: true, mode: "tx"}
	result := make(chan error, 1)
	go func() { result <- c.perform(ctx, action{ctx, 2, "connect", "TEST", nil}) }()
	exchange(t, peer, "\x01BCO\x17", "\x01BCO00000\x17")
	exchange(t, peer, "\x01BCOTEST\x17", "\x01OCO\x0a\x17")
	if err := <-result; err == nil || !strings.Contains(err.Error(), "MYCALL fehlt") {
		t.Fatal(err)
	}
}

func idleChannels(t *testing.T, peer net.Conn) {
	t.Helper()
	for i := 0; i < 10; i++ {
		ctl := string([]byte{byte(0x40 + i)})
		exchange(t, peer, "\x01"+ctl+"CO\x17", "\x01"+ctl+"CO00000\x17")
	}
}

func TestNativeRXOnlyMonitor(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan Event, 8)
	s := New(Config{Open: func(context.Context) (aea.Port, error) { return host, nil }, Event: func(e Event) { events <- e }, Poll: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for _, v := range []string{"OPPA", "KI$00", "RWN", "HO$03", "XOY"} {
		request := v[:2]
		reply := v
		exchange(t, peer, "\x01O"+request+"\x17", "\x01O"+reply+"\x17")
	}
	exchange(t, peer, "\x01OXON\x17", "\x01OXO\x00\x17")
	for _, v := range []string{"XON", "HPY", "MLN0CALL", "MN0"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	exchange(t, peer, "\x01OMN4\x17", "\x01OMN\x00\x17")
	exchange(t, peer, "\x01OMN\x17", "\x01OMN4\x17")
	if ready := <-events; ready.Kind != "ready" || !strings.Contains(ready.Text, "MONITOR 4") {
		t.Fatal(ready)
	}
	if mode := <-events; mode.Text != "rx" {
		t.Fatal(mode)
	}
	for _, a := range []struct{ kind, text string }{{"tnc-mode", "tx:confirm"}, {"tnc-mode", "standalone:confirm"}, {"connect", "TEST"}, {"disconnect", ""}, {"send", "test"}} {
		if err := s.Action(ctx, 1, a.kind, a.text); err == nil {
			t.Fatal(a)
		}
	}
	exchange(t, peer, "\x01OGG\x17", "\x01?TEST>QST RX\x17")
	if frame := <-events; frame.Kind != "monitor" || frame.Text != "TEST>QST RX" {
		t.Fatal(frame)
	}
	cancel()
	<-done
}
