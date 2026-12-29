package network

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func perform(t *testing.T, m *Manager, action, id string, node Node) {
	t.Helper()
	if err := m.Execute(Request{Action: action, Revision: m.Snapshot().Revision, ID: id, Node: node, Confirm: true}); err != nil {
		t.Fatal(err)
	}
}

func TestDirectoryPersistsOffline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "nodes.json")
	m, err := New(path, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	s := m.Snapshot()
	if s.Enabled || s.AllowConnect {
		t.Fatal("engine enabled by default")
	}
	n := Node{Call: "test-0", Kind: "axudp", Port: 1, Host: "Node.Example", UDP: 10093, Retry: true, Mailbox: "mbox-2", Convers: "Chat", Forward: true}
	perform(t, m, "save", "", n)
	got := m.Snapshot().Remotes[0]
	if got.Map != "MAP TEST-0 node.example UDP 10093 B" || got.Call != "TEST" || got.Mailbox != "MBOX-2" || got.Convers != "CHAT" {
		t.Fatal(got)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if err := m.Execute(Request{Action: "delete", ID: got.Key, Revision: s.Revision}); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if err := m.Execute(Request{Action: "connect", ID: got.Key, Revision: m.Snapshot().Revision, Confirm: true}); err == nil {
		t.Fatal("offline connect")
	}
	n.UDP = 10094
	perform(t, m, "save", got.Key, n)
	perform(t, m, "save", "", Node{Call: "TEST", Kind: "radio", Port: 3})
	again, err := New(path, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	s = again.Snapshot()
	if len(s.Remotes) != 2 || s.Remotes[0].UDP != 10094 || s.Remotes[0].State != "idle" || !s.Remotes[0].Forward {
		t.Fatal(s)
	}
	for _, r := range s.Remotes {
		perform(t, again, "delete", r.Key, Node{})
	}
	if list, err := load(path); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestRejectInvalidAndUnwritableDirectory(t *testing.T) {
	for _, n := range []Node{
		{Call: "TEST\rBYE", Kind: "netrom"}, {Call: "TEST-16", Kind: "netrom"}, {Call: "TEST", Kind: "unknown"},
		{Call: "TEST", Kind: "axip", Port: 1, Host: "ip\nMAP x"}, {Call: "TEST", Kind: "axudp", Host: "localhost", Port: 2},
		{Call: "TEST", Kind: "radio", Port: 0}, {Call: "TEST", Kind: "netrom", Port: 2}, {Call: "TEST", Kind: "netrom", Forward: true},
	} {
		if n.validate() == nil {
			t.Fatal(n)
		}
	}
	path := filepath.Join(t.TempDir(), "store")
	m, err := New(path, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	st := m.Snapshot()
	if m.Execute(Request{Action: "save", Revision: st.Revision, Node: Node{Call: "TEST", Kind: "netrom"}}) == nil || len(m.Snapshot().Remotes) != 0 {
		t.Fatal("failed save changed memory")
	}
	bad := filepath.Join(path, "bad.json")
	if err := os.WriteFile(bad, []byte("[] garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(bad, nil, false); err == nil {
		t.Fatal("corrupt file accepted")
	}
}

type fakeEngine struct {
	attempts chan string
	drop     chan struct{}
}

func (f fakeEngine) Tables(ctx context.Context) (Tables, error) {
	return Tables{Local: "LAB", Ports: []string{"1 RF"}}, nil
}

func (f fakeEngine) Run(ctx context.Context, n Node, up func()) error {
	f.attempts <- n.Call
	up()
	if n.Kind == "radio" {
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case <-f.drop:
		return errors.New("offline")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRetryIsolationAndStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.json")
	synctest.Test(t, func(t *testing.T) {
		f := fakeEngine{make(chan string, 10), make(chan struct{})}
		m, err := New(path, f, true)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		for _, n := range []Node{
			{Call: "IP", Kind: "axip", Port: 2, Host: "example.org", Retry: true},
			{Call: "RF", Kind: "radio", Port: 1},
		} {
			perform(t, m, "save", "", n)
			if err := m.Execute(Request{Action: "connect", ID: n.ID(), Revision: m.Snapshot().Revision}); err == nil {
				t.Fatal("no confirmation")
			}
			perform(t, m, "connect", n.ID(), Node{})
			if got := <-f.attempts; got != n.Call {
				t.Fatal(got)
			}
		}
		synctest.Wait()
		ip := m.Snapshot().Remotes[0]
		if ip.State != "connected" {
			t.Fatal(ip)
		}
		if m.Execute(Request{Action: "delete", Revision: m.Snapshot().Revision, ID: ip.Key}) == nil {
			t.Fatal("active record deleted")
		}
		f.drop <- struct{}{}
		synctest.Wait()
		s := m.Snapshot()
		if s.Remotes[0].State != "waiting" || s.Remotes[1].State != "connected" || !s.Online {
			t.Fatal(s)
		}
		time.Sleep(9 * time.Second)
		if len(f.attempts) != 0 {
			t.Fatal("early retry")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if <-f.attempts != "IP" || m.Snapshot().Remotes[0].State != "connected" {
			t.Fatal("no retry")
		}
		f.drop <- struct{}{}
		synctest.Wait()
		perform(t, m, "disconnect", ip.Key, Node{})
		time.Sleep(time.Minute)
		if len(f.attempts) != 0 || m.Snapshot().Remotes[0].State != "idle" {
			t.Fatal("retry after disconnect")
		}
	})
}
