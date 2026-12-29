package aea

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestInhibitTransmit(t *testing.T) {
	for _, tc := range []struct {
		name, ack, read string
		bad             bool
	}{{"ok", "\x00", "N", false}, {"rejected", "\x0b", "", true}, {"wrong readback", "\x00", "Y", true}} {
		t.Run(tc.name, func(t *testing.T) {
			host, peer := net.Pipe()
			defer host.Close()
			defer peer.Close()
			done := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				done <- InhibitTransmit(ctx, host)
			}()
			exchange(t, peer, "\x01OXON\x17", "\x01OXO"+tc.ack+"\x17")
			if tc.read != "" {
				exchange(t, peer, "\x01OXO\x17", "\x01OXO"+tc.read+"\x17")
			}
			err := <-done
			if (err != nil) != tc.bad {
				t.Fatalf("error %v", err)
			}
		})
	}
}
func TestInhibitTransmitTimeout(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	go func() { b := make([]byte, 6); peer.Read(b) }()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := InhibitTransmit(ctx, host)
	if err == nil || !strings.Contains(err.Error(), "uncertain") {
		t.Fatal(err)
	}
}
