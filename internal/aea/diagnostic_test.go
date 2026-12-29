package aea

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestDiagnoseKISS(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lastROM string
		poll    byte
	}{
		{"receive and return", "$29", 'N'},
		{"polled receive and return", "$29", 'Y'},
		{"firmware parse failure still returns", "\x07", 'N'},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, peer := net.Pipe()
			defer host.Close()
			defer peer.Close()
			peer.SetDeadline(time.Now().Add(4 * time.Second))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			received := make(chan string, 1)
			result := make(chan error, 1)
			go func() {
				result <- DiagnoseKISS(ctx, host, DiagnosticConfig{
					Listen:  250 * time.Millisecond,
					OnFrame: func(frame []byte) { received <- string(frame) },
				})
			}()
			for _, step := range []struct{ request, reply string }{
				{"\xc0\xff\xc0", "\r\ncmd:"},
				{"KISS OFF\r", "KISS was ON\r\ncmd:"},
				{"HOST ON\r", ""},
				{"\x01\x01OGG\x17", "\x01OGG\x00\x17"},
				{"\x01OOP\x17", "\x01OOPPA\x17"},
				{"\x01ORW\x17", "\x01ORWY\x17"},
				{"\x01OKI\x17", "\x01OKIN\x17"},
				{"\x01OCE\x17", "\x01OCET\x17"},
				{"\x01OTR\x17", "\x01OTRN\x17"},
				{"\x01OHI\x17", "\x01OHIN\x17"},
				{"\x01OBE\x17", "\x01OBEE 0\x17"},
				{"\x01OHP\x17", "\x01OHP" + string(tc.poll) + "\x17"},
				{"\x01OAE$0006\x17", "\x01OAE\x00\x17"},
				{"\x01OMM\x17", "\x01OMM$86\x17"},
				{"\x01OMM\x17", "\x01OMM$07\x17"},
				{"\x01OMM\x17", "\x01OMM" + tc.lastROM + "\x17"},
			} {
				exchange(t, peer, step.request, step.reply)
			}
			if tc.lastROM == "$29" {
				if tc.poll == 'Y' {
					exchange(t, peer, "\x01OGG\x17", "\x01?packet\x17")
				} else if _, err := peer.Write([]byte("\x01?packet\x17")); err != nil {
					t.Fatal(err)
				}
				if got := await(t, received); got != "packet" {
					t.Fatal(got)
				}
				if tc.poll == 'Y' {
					cancel()
				}
			}
			exchange(t, peer, "\x01OHON\x17", "\r\ncmd:")
			exchange(t, peer, "KISS ON\r", "KISS was OFF\r\ncmd:")
			exchange(t, peer, "HOST ON\r", "")
			if err := await(t, result); (err == nil) != (tc.lastROM == "$29" && tc.poll == 'N') {
				t.Fatalf("diagnosis returned %v", err)
			}
		})
	}
}
