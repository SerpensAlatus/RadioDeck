package core

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestActivityRing(t *testing.T) {
	c := New()
	at := time.Unix(120, 0)
	for range 201 {
		c.addAt(at, 0, "ui", "frame")
	}
	c.addAt(at, 1, "tx", "text")
	c.addAt(at, 0, "system", "ready")
	s := c.Snapshot()
	if len(s.Events) != 200 || s.Activity[0] != (Activity{Second: 120, RX: 201, TX: 1}) {
		t.Fatal("counters must be independent of log truncation", s.Activity[0])
	}
	c.addAt(at.Add(time.Minute), 2, "rx", "next minute")
	next := c.Snapshot()
	if next.Activity[0] != (Activity{Second: 180, RX: 1}) || next.RX != 202 || next.TX != 1 || s.Activity[0].RX != 201 {
		t.Fatal("incorrect rollover or snapshot mutation", next.Activity[0])
	}
	c.Reset("Native", "TEST", false)
	c.NativeEvent(0, "monitor", "frame", 0)
	c.NativeEvent(1, "tx", "data", 0)
	c.Packet("control", "KISS frame")
	c.Packet("invalid", "invalid frame")
	if s := c.Snapshot(); s.RX != 3 || s.TX != 1 || s.Now.Before(s.Started) {
		t.Fatal("incorrect new session totals", s.RX, s.TX)
	}
}

func TestDemoTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New()
		ctx, cancel := context.WithCancel(t.Context())
		wait := c.DemoTraffic(ctx)
		defer func() { cancel(); wait() }()
		initial := c.Snapshot()
		time.Sleep(4 * time.Second)
		if c.Snapshot().RX <= initial.RX {
			t.Fatal("no new demo frames")
		}
		if err := c.TNCMode("standalone", true); err != nil {
			t.Fatal(err)
		}
		paused := c.Snapshot()
		time.Sleep(5 * time.Second)
		if s := c.Snapshot(); s.RX != paused.RX || s.TX != 0 {
			t.Fatal("traffic in standalone")
		}
	})
}
