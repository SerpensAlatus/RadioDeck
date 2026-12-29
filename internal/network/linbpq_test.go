package network

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func testBPQ(t *testing.T) (*LinBPQ, net.Conn) {
	t.Helper()
	b, err := NewLinBPQ("127.0.0.1:8011", "deck", "test")
	if err != nil {
		t.Fatal(err)
	}
	host, peer := net.Pipe()
	t.Cleanup(func() { host.Close(); peer.Close() })
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	b.dial = func(context.Context, string, string) (net.Conn, error) { return host, nil }
	return b, peer
}

const version = "LAB:TEST1-1} Version 6.0.25.41 (64 bit)\r"

func exchange(t *testing.T, p net.Conn, want, reply string) {
	t.Helper()
	data := make([]byte, len(want))
	if _, err := io.ReadFull(p, data); err != nil || string(data) != want {
		t.Fatalf("command %q, want %q (%v)", data, want, err)
	}
	for len(reply) > 0 {
		n := min(13, len(reply))
		if _, err := io.WriteString(p, reply[:n]); err != nil {
			t.Fatal(err)
		}
		reply = reply[n:]
	}
}

func TestTables(t *testing.T) {
	b, p := testBPQ(t)
	var tables Tables
	result := make(chan error, 1)
	go func() { var err error; tables, err = b.Tables(t.Context()); result <- err }()
	exchange(t, p, "deck\rtest\rVERSION\r", "Welcome\r"+version)
	for _, q := range []struct{ cmd, text string }{
		{"PORTS", "Ports\r  1 Internet   \r  2 Local"},
		{"NODES", "Nodes\rLAB2:TEST2-1"},
		{"ROUTES", "Routes\r> 1 TEST2-1 200 1"},
		{"LINKS", "Links"},
		{"USERS", "G8BPQ Network System 6.0\rTNC Uplink"},
	} {
		exchange(t, p, q.cmd+"\rVERSION\r", "LAB:TEST1-1} "+q.text+"\r"+version)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if tables.Local != "LAB:TEST1-1" || len(tables.Ports) != 2 || tables.Nodes[0] != "LAB2:TEST2-1" || len(tables.Links) != 0 || len(tables.Routes) != 1 || tables.Users[0] != "TNC Uplink" {
		t.Fatal(tables)
	}
}

func TestConnectPaths(t *testing.T) {
	for _, tc := range []struct {
		node                       Node
		check, response, cmd, peer string
	}{
		{Node{Call: "TEST2-1", Kind: "axip", Host: "example.net", Port: 1}, "AXRESOLVER 1", "AXIP Resolver info for Port 1\rTEST2-1 = example.net 0 = 192.0.2.1 B", "C 1 !TEST2-1", "TEST2-1"},
		{Node{Call: "TEST2-1", Kind: "axudp", Host: "example.net", Port: 1, UDP: 10093}, "AXRESOLVER 1", "AXIP Resolver info for Port 1\rTEST2-1 = example.net 10093 = 192.0.2.1 B", "C 1 !TEST2-1", "TEST2-1"},
		{Node{Call: "TEST2-1", Kind: "radio", Port: 3}, "PORTS", "Ports\r 3 RF", "C 3 !TEST2-1", "TEST2-1"},
		{Node{Call: "TEST2-1", Kind: "netrom"}, "NODES TEST2-1", "Routes to: LAB2:TEST2-1\r 200 6 1 TEST2-1", "C TEST2-1", "LAB2:TEST2-1"},
	} {
		t.Run(tc.node.Kind, func(t *testing.T) {
			b, p := testBPQ(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			up := make(chan struct{})
			done := make(chan error, 1)
			go func() { done <- b.Run(ctx, tc.node, func() { close(up) }) }()
			exchange(t, p, "deck\rtest\rVERSION\r", version)
			exchange(t, p, tc.check+"\rVERSION\r", "LAB:TEST1-1} "+tc.response+"\r"+version)
			exchange(t, p, tc.cmd+"\r", "LAB:TEST1-1} Connected to "+tc.peer+"\r")
			select {
			case <-up:
			case err := <-done:
				t.Fatal(err)
			case <-time.After(time.Second):
				t.Fatal("no connection")
			}
			if tc.node.Kind == "axudp" {
				exchange(t, p, "", "Disconnected from Node - Telnet Session kept\r")
				select {
				case err := <-done:
					if err == nil || err.Error() != "Gegenstelle getrennt" {
						t.Fatal(err)
					}
				case <-time.After(time.Second):
					t.Fatal("link loss without EOF ignored")
				}
			} else {
				cancel()
				<-done
			}
			if n, err := p.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
				t.Fatal(n, err)
			}
		})
	}
}

func TestMappingRequired(t *testing.T) {
	b, p := testBPQ(t)
	result := make(chan error, 1)
	go func() {
		result <- b.Run(t.Context(), Node{Call: "TEST2-1", Kind: "axudp", Port: 1, UDP: 10093, Host: "example.net"}, func() { t.Error("unexpected up") })
	}()
	exchange(t, p, "deck\rtest\rVERSION\r", version)
	exchange(t, p, "AXRESOLVER 1\rVERSION\r", "LAB:TEST1-1} AXIP Resolver info for Port 1\rTEST2-1 = example.net 0 = 192.0.2.1 B\r"+version)
	if err := <-result; err == nil || !strings.Contains(err.Error(), "MAP") {
		t.Fatal(err)
	}
	if _, err := p.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal(err)
	}
	for _, addr := range []string{"192.0.2.1:8011", "localhost:8011", "127.0.0.1:0"} {
		if _, err := NewLinBPQ(addr, "deck", "test"); err == nil {
			t.Fatal(addr)
		}
	}
}
