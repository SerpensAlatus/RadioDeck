package core

import "testing"

func TestModePreservesChannelsAndSimulation(t *testing.T) {
	c := New()
	if err := c.TNCMode("tx", false); err != nil {
		t.Fatal(err)
	}
	if err := c.Action(3, "connect", "N0CALL-1 via DB0XYZ"); err != nil {
		t.Fatal(err)
	}
	if err := c.Mode("emergency"); err != nil {
		t.Fatal(err)
	}
	if err := c.Action(3, "send", "test"); err != nil {
		t.Fatal(err)
	}
	s := c.Snapshot()
	if !s.Channels[3].Connected || s.Mode != "emergency" || s.RX != 1 || s.TX != 1 {
		t.Fatalf("unexpected state: %+v", s)
	}
	if s.Channels[0].Connected {
		t.Fatal("wrong channel")
	}
}
func TestInvalidActions(t *testing.T) {
	c := New()
	for _, f := range []func() error{func() error { return c.Action(-1, "connect", "X") }, func() error { return c.Action(0, "send", "X") }, func() error { return c.Mode("other") }} {
		if f() == nil {
			t.Fatal("expected error")
		}
	}
}

func TestSubscriptionAndHardwareActionsFailClosed(t *testing.T) {
	c := New()
	events, cancel := c.Subscribe()
	defer cancel()
	c.Reset("AEA test", "N0CALL", false)
	select {
	case <-events:
	default:
		t.Fatal("missing state change")
	}
	if err := c.Action(0, "connect", "N0CALL"); err == nil {
		t.Fatal("real connect must not be simulated")
	}
	c.Record("rx", "monitor")
	s := c.Snapshot()
	if s.RX != 1 || s.Events[len(s.Events)-1].Text != "monitor" {
		t.Fatalf("bad monitor: %+v", s)
	}
}

func TestUnchangedNativeStatusNotRepeated(t *testing.T) {
	c := New()
	c.Reset("AEA native", "N0CALL", false)
	c.NativeEvent(2, "status", "00000", 0)
	before := len(c.Snapshot().Events)
	c.NativeEvent(2, "status", "00000", 0)
	if n := len(c.Snapshot().Events); n != before {
		t.Fatalf("unchanged status appended: %d -> %d", before, n)
	}
	c.NativeEvent(2, "status", "41000CALL", 1)
	if len(c.Snapshot().Events) != before+1 {
		t.Fatal("changed status lost")
	}
	c.NativeEvent(0, "tnc_mode", "tx", 0)
	if c.Snapshot().XMITOK != "ON" {
		t.Fatal("TX state missing")
	}
	c.NativeEvent(0, "offline", "lost", 0)
	if c.Snapshot().TNCMode != "unknown" || c.Snapshot().XMITOK != "unbekannt" {
		t.Fatal("unsafe offline state")
	}
}

func TestFirstConfirmedConnectedStatusAfterARM(t *testing.T) {
 c:=New()
 c.Reset("AEA native","N0CALL",false)
 c.NativeEvent(0,"tnc_mode","tx",0)
 c.NativeEvent(4,"status","41000TEST-1",0)
 if ch:=c.Snapshot().Channels[4];!ch.Connected||ch.Direction!="inbound"{t.Fatal(ch)}
 c.NativeEvent(5,"connecting","Connect TEST-2",0)
 c.NativeEvent(5,"status","41000TEST-2",0)
 if ch:=c.Snapshot().Channels[5];!ch.Connected||ch.Direction!="outbound"{t.Fatal(ch)}
}
