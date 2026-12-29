package main

import (
	"context"
	"fmt"
	"net"
	"time"

	"radiodeck/internal/core"
	"radiodeck/internal/kiss"
)

type dialFunc func(context.Context, string, string) (net.Conn, error)

// Dire Wolf owns the sound card and PTT. Only read the KISS stream, never
// configure the modem or write application data to the connection.
func startDireWolf(ctx context.Context, c *core.Core, addr string, dial dialFunc) func() {
	return runReceiver(ctx, c, func() error {
		c.HardwareState("connecting")
		timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
		conn, err := dial(timeout, "tcp", addr)
		cancel()
		if err != nil {
			return err
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		c.HardwareState("connected")
		return kiss.Receive(conn, func(port byte, raw []byte) {
			kind, text := decodeFrame(raw)
			c.Packet(kind, fmt.Sprintf("KISS %d · %s", port, text))
		})
	})
}
