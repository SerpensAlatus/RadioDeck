package station

import (
	"context"
	"errors"
	"testing"
	"time"

	"radiodeck/internal/core"
)

func TestSwitchLifecycle(t *testing.T) {
	starts := 0
	running := false
	b := Backend{Hardware: Hardware{ID: "rx", Label: "Empfänger"}, Start: func(ctx context.Context, c *core.Core) func() {
		if running {
			t.Fatal("overlapping sessions")
		}
		starts++
		running = true
		c.HardwareState("connected")
		return func() {
			if ctx.Err() == nil {
				t.Error("missing cancellation")
			}
			c.Packet("monitor", "old")
			running = false
		}
	}}
	s, err := New("TEST", Simulation, b, Backend{Hardware: Hardware{ID: "disabled", Unavailable: "no device"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	initial := s.Snapshot()
	for _, r := range []Request{
		{Action: "mode", Text: "emergency"}, {Action: "tnc-mode", Text: "tx"},
		{Action: "connect", Channel: 2, Text: "TEST"}, {Action: "send", Channel: 2, Text: "hello"},
	} {
		if err := s.Execute(r); err != nil {
			t.Fatal(err)
		}
	}
	change := Request{Action: "hardware", Text: "rx", Session: initial.Session}
	if err := s.Execute(change); !errors.Is(err, ErrConfirm) {
		t.Fatal(err)
	}
	for _, id := range []string{"disabled", "imaginary"} {
		if err := s.Execute(Request{Action: "hardware", Text: id, Session: initial.Session, Confirm: true}); err == nil {
			t.Fatal(id)
		}
	}
	if starts != 0 || !s.Snapshot().Channels[2].Connected {
		t.Fatal("changed before authorization")
	}
	events, cancel := s.Subscribe()
	defer cancel()
	change.Confirm = true
	if err := s.Execute(change); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-time.After(time.Second):
		t.Fatal("no change notification")
	}
	next := s.Snapshot()
	if next.TNCMode != "unknown" || next.Mode != "emergency" || next.Channels[2].Connected || next.TX+next.RX != 0 || next.Session == initial.Session || starts != 1 {
		t.Fatalf("session reset: %+v", next)
	}
	for _, session := range []string{"", initial.Session} {
		if err := s.Execute(Request{Action: "mode", Text: "normal", Session: session}); !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"send", "connect", "disconnect", "tnc-mode"} {
		if err := s.Execute(Request{Action: kind, Text: "tx", Session: next.Session}); err == nil {
			t.Fatal(kind)
		}
	}
	change.Session = next.Session
	if err := s.Execute(change); err != nil || starts != 1 {
		t.Fatal("active driver restarted", err)
	}
	change.Text = Simulation
	if err := s.Execute(change); err != nil {
		t.Fatal(err)
	}
	last := s.Snapshot()
	if running || last.RX != 0 || last.TNCMode != "rx" || last.Mode != "emergency" || len(last.Events) != 1 {
		t.Fatal(last)
	}
}

func TestSwitchProtectsNativeSession(t *testing.T) {
	var c *core.Core
	b := Backend{Hardware: Hardware{ID: "tnc", Label: "TNC", Controls: true}, Start: func(_ context.Context, current *core.Core) func() {
		c = current
		c.SetNativeAction(func(context.Context, int, string, string) error { t.Fatal("unrequested TNC action"); return nil })
		return func() {}
	}}
	s, err := New("TEST", "tnc", b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := Request{Action: "hardware", Text: Simulation, Session: s.Snapshot().Session, Confirm: true}
	blocked := func() {
		t.Helper()
		if err := s.Execute(r); err == nil || s.Snapshot().Hardware.ID != "tnc" {
			t.Fatal("unsafe change")
		}
	}
	blocked()
	c.NativeEvent(0, "tnc_mode", "tx", 0)
	blocked()
	c.NativeEvent(0, "tnc_mode", "rx", 0)
	c.NativeEvent(1, "status", "41000TEST", 1)
	blocked()
	c.NativeEvent(1, "status", "01000", 1)
	blocked()
	c.NativeEvent(1, "status", "00000", 0)
	if err := s.Execute(r); err != nil {
		t.Fatal(err)
	}
	if err := s.Execute(Request{Action: "tnc-mode", Text: "tx", Session: s.Snapshot().Session}); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchWaitsForAction(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	stopped := make(chan struct{})
	b := Backend{Hardware: Hardware{ID: "test", Controls: true}, Start: func(_ context.Context, c *core.Core) func() {
		c.NativeEvent(0, "tnc_mode", "rx", 0)
		c.SetNativeAction(func(context.Context, int, string, string) error {
			close(entered)
			<-release
			c.NativeEvent(0, "tnc_mode", "tx", 0)
			return nil
		})
		return func() { close(stopped) }
	}}
	s, err := New("TEST", "test", b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	session := s.Snapshot().Session
	result := make(chan error, 1)
	go func() { result <- s.Execute(Request{Action: "tnc-mode", Text: "tx", Session: session}) }()
	<-entered
	change := make(chan error, 1)
	go func() {
		change <- s.Execute(Request{Action: "hardware", Text: Simulation, Session: session, Confirm: true})
	}()
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := <-change; err == nil {
		t.Fatal("switch ignored TX mode")
	}
	select {
	case <-stopped:
		t.Fatal("stopped despite TX")
	default:
	}
}

func TestConcurrentRequestsUseSingleSession(t *testing.T) {
	b := Backend{Hardware: Hardware{ID: "rx"}, Start: func(context.Context, *core.Core) func() { return func() {} }}
	s, err := New("TEST", Simulation, b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	session := s.Snapshot().Session
	results := make(chan error, 2)
	for range 2 {
		go func() {
			results <- s.Execute(Request{Action: "hardware", Text: "rx", Session: session, Confirm: true})
		}()
	}
	if err := <-results; err != nil {
		if !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	} else if err := <-results; !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
}

func TestNativeARMPolicy(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var calls []string
		driver := Backend{Hardware: Hardware{ID: "pk232", Controls: true, TXAllowed: enabled}, Start: func(_ context.Context, c *core.Core) func() {
			c.HardwareState("polling")
			c.NativeEvent(0, "tnc_mode", "rx", 0)
			c.SetNativeAction(func(_ context.Context, ch int, kind, text string) error {
				calls = append(calls, kind+" "+text)
				if kind == "tnc-mode" {
					mode := "rx"
					if text == "tx:confirm" {
						mode = "tx"
					}
					c.NativeEvent(0, "tnc_mode", mode, 0)
				}
				return nil
			})
			return func() {}
		}}
		s, err := New("TEST", "pk232", driver)
		if err != nil {
			t.Fatal(err)
		}
		id := s.Snapshot().Session
		run := func(action, text string, confirm bool) error {
			return s.Execute(Request{Action: action, Text: text, Confirm: confirm, Session: id})
		}
		if err := s.Execute(Request{Action: "arm", Confirm: true}); !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
		if run("arm", "", false) == nil || run("tnc-mode", "tx", true) == nil || run("tnc-mode", "standalone", true) == nil || run("connect", "TEST", true) == nil || run("send", "data", true) == nil || run("disconnect", "", true) == nil || len(calls) != 0 {
			t.Fatal("TX before ARM", calls)
		}
		err = run("arm", "", true)
		if !enabled {
			if err == nil || len(calls) != 0 {
				t.Fatal("RX-only bypass", calls)
			}
			s.Close()
			continue
		}
		if err != nil || s.Snapshot().XMITOK != "ON" {
			t.Fatal(err, calls)
		}
		if run("connect", "TEST", false) != nil || run("send", "data", false) != nil || run("disconnect", "", false) != nil {
			t.Fatal(calls)
		}
		if run("disarm", "", false) != nil || s.Snapshot().XMITOK != "OFF" || run("connect", "TEST", true) == nil {
			t.Fatal(calls)
		}
		if run("arm", "", true) != nil {
			t.Fatal(calls)
		}
		s.Close()
		if s.Snapshot().XMITOK != "OFF" {
			t.Fatal("clean shutdown did not disarm", calls)
		}
	}
}
