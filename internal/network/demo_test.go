package network

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestDemoNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewDemo()
		defer m.Close()
		synctest.Wait()
		s := m.Snapshot()
		if !s.Demo || !s.Online || len(s.Remotes) != 3 || len(s.Tables.Routes) == 0 || m.path != "" {
			t.Fatalf("demo directory: %+v", s)
		}
		if err := m.Execute(Request{Action: "save", Revision: s.Revision, Node: Node{Kind: "netrom", Call: "TEST"}}); err != nil {
			t.Fatal(err)
		}
		s = m.Snapshot()
		if len(s.Remotes) != 4 {
			t.Fatal("in-memory node missing")
		}
		id := s.Remotes[0].Key
		if err := m.Execute(Request{Action: "connect", ID: id, Revision: s.Revision, Confirm: true}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		s = m.Snapshot()
		if s.Remotes[0].State != "connected" {
			t.Fatal("virtual connection failed")
		}
		if err := m.Execute(Request{Action: "disconnect", ID: id, Revision: s.Revision}); err != nil {
			t.Fatal(err)
		}
		if m.Snapshot().Remotes[0].State != "idle" {
			t.Fatal("virtual disconnect failed")
		}
		fresh := NewDemo()
		defer fresh.Close()
		if len(fresh.Snapshot().Remotes) != 3 {
			t.Fatal("demo nodes persisted across instances")
		}
	})
}
