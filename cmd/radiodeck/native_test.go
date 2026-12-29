package main

import (
	"context"
	"errors"
	"io"
	"net"
	"radiodeck/internal/aea"
	"radiodeck/internal/core"
	"radiodeck/internal/nativeax25"
	"testing"
	"time"
)

func hostExchange(t *testing.T, p net.Conn, want, reply string) {
	t.Helper()
	p.SetDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, len(want))
	if _, e := io.ReadFull(p, b); e != nil || string(b) != want {
		t.Fatalf("got %x %v want %x", b, e, want)
	}
	if reply != "" {
		if _, e := io.WriteString(p, reply); e != nil {
			t.Fatal(e)
		}
	}
}
func TestStandaloneReleasesPortBeforeReacquisition(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	host2, peer2 := net.Pipe()
	defer peer2.Close()
	ports := make(chan aea.Port, 2)
	ports <- host
	ports <- host2
	c := core.New()
	c.Reset("native", "N0CALL", false)
	m := &nativeManager{lifetime: context.Background(), core: c, call: "N0CALL", allowTX: true, open: func(context.Context) (aea.Port, error) { return <-ports, nil }}
	started := make(chan error, 1)
	go func() { started <- m.start(context.Background()) }()
	for _, v := range []string{"OPPA", "KI$00", "RWN", "HO$03", "XON", "HPY", "MLN0CALL", "MN4"} {
		hostExchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		result <- m.action(ctx, 0, "tnc-mode", "tx:confirm")
	}()
	for i := 0; i < 10; i++ {
		ctl := string([]byte{byte(0x40 + i)})
		hostExchange(t, peer, "\x01"+ctl+"CO\x17", "\x01"+ctl+"CO00000\x17")
	}
	hostExchange(t, peer, "\x01OXO\x17", "\x01OXON\x17")
	hostExchange(t, peer, "\x01OXOY\x17", "\x01OXO\x00\x17")
	hostExchange(t, peer, "\x01OXO\x17", "\x01OXOY\x17")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	go func() { result <- m.action(context.Background(), 0, "tnc-mode", "standalone:confirm") }()
	for i := 0; i < 10; i++ {
		ctl := string([]byte{byte(0x40 + i)})
		hostExchange(t, peer, "\x01"+ctl+"CO\x17", "\x01"+ctl+"CO00000\x17")
	}
	hostExchange(t, peer, "\x01OXO\x17", "\x01OXOY\x17")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := peer.Read(b[:]); err != io.EOF {
		t.Fatalf("port still open: %v", err)
	}
	s := c.Snapshot()
	if s.TNCMode != "standalone" || s.XMITOK != "unbekannt" || s.TNCState != "freigegeben" {
		t.Fatal(s)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		result <- m.action(ctx, 0, "tnc-mode", "rx")
	}()
	for _, v := range []string{"OPPA", "KI$00", "RWN", "HO$03", "XOY"} {
		hostExchange(t, peer2, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	hostExchange(t, peer2, "\x01OXON\x17", "\x01OXO\x00\x17")
	hostExchange(t, peer2, "\x01OXO\x17", "\x01OXON\x17")
	for _, v := range []string{"HPY", "MLN0CALL", "MN4"} {
		hostExchange(t, peer2, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	s = c.Snapshot()
	if s.TNCMode != "rx" || s.XMITOK != "OFF" {
		t.Fatal(s)
	}
}

func TestProfileChangeRequiresConfirmationBeforeOpening(t *testing.T) {
	done := make(chan struct{})
	close(done)
	opened := false
	m := &nativeManager{lifetime: context.Background(), core: core.New(), current: &nativeRun{done: done, err: nativeax25.ErrProfileMismatch}, open: func(context.Context) (aea.Port, error) { opened = true; return nil, errors.New("unexpected open") }}
	err := m.action(context.Background(), 0, "tnc-mode", "rx")
	if !errors.Is(err, nativeax25.ErrConfirmationRequired) || opened {
		t.Fatalf("err=%v opened=%v", err, opened)
	}
}

func TestNativeCancellationClosesPortWithoutStandalone(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := core.New()
	c.Reset("AEA native AX.25", "N0CALL", false)
	m := &nativeManager{lifetime: ctx, core: c, call: "N0CALL", open: func(context.Context) (aea.Port, error) {
		return host, nil
	}}
	started := make(chan error, 1)
	go func() { started <- m.start(ctx) }()
	for _, v := range []string{"OPPA", "KI$00", "RWN", "HO$03", "XON", "HPY", "MLN0CALL", "MN4"} {
		hostExchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-m.current.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not stop TNC session")
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if n, err := peer.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("unexpected command or port still open: %d %v", n, err)
	}
	if s := c.Snapshot(); s.TNCMode != "unknown" || s.XMITOK != "unbekannt" || s.InitError != "" {
		t.Fatal(s)
	}
}

func TestNativeCockpitReceiveAndLoss(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	c := core.New()
	c.Reset("native", "N0CALL", false)
	updates, unsub := c.Subscribe()
	defer unsub()
	m := &nativeManager{lifetime: t.Context(), core: c, call: "N0CALL", open: func(context.Context) (aea.Port, error) { return host, nil }}
	started := make(chan error, 1)
	go func() { started <- m.start(t.Context()) }()
	for _, v := range []string{"OPPA", "KI$00", "RWN", "HO$03", "XON", "HPY", "MLN0CALL", "MN1"} {
		hostExchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	hostExchange(t, peer, "\x01OGG\x17", "\x01?TEST>QST RX\x17")
	hostExchange(t, peer, "\x01OGG\x17", "\x01BCO41100TEST\x17")
	timeout := time.After(2 * time.Second)
	for {
		select {
		case <-timeout:
			t.Fatal("status update missing")
		case <-updates:
			st := c.Snapshot()
			if !st.Channels[2].Connected {
				continue
			}
			if st.TNCState != "polling" || st.XMITOK != "OFF" || st.TX != 0 || st.RX != 1 ||
				st.MonitorSettings == "" || st.Channels[2].Peer != "TEST" || st.Channels[2].Outstanding != 1 {
				t.Fatal(st)
			}
			peer.Close()
			<-m.current.done
			st = c.Snapshot()
			if st.TNCState != "stopped" || st.XMITOK != "unbekannt" || st.InitError == "" || st.Channels[2].Connected || st.Channels[2].Outstanding != 0 {
				t.Fatal(st)
			}
			return
		}
	}
}
