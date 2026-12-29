package main

import (
	"context"
	"fmt"
	"log"
	"radiodeck/internal/aea"
	"radiodeck/internal/aeaserial"
	"radiodeck/internal/core"
)

// startAEA accepts only an already provisioned TNC. It does not configure,
// reset, log into MailDrop, connect or transmit.
func startAEA(ctx context.Context, c *core.Core, device string, baud int, p aea.Profile, fixedRTS bool) func() {
	s := aea.NewSession(aea.SessionConfig{
		Profile: p, SingleConnection: true, RequirePTTInhibit: true, SkipFirmwareQuery: true, RequireHost01: p == aea.RAWHDLC,
		Open: func(ctx context.Context) (aea.Port, error) {
			return aeaserial.OpenWithLineMode(ctx, device, baud, fixedRTS)
		},
		OnState:   func(state aea.State) { c.HardwareState(string(state)) },
		OnReady:   func(f aea.Firmware) { c.HardwareReady("nicht abgefragt") },
		OnError:   func(err error) { c.Record("system", "AEA Fehler: "+err.Error()) },
		OnMonitor: func(data []byte) { c.Packet("monitor", string(data)) },
		OnFrame:   func(data []byte) { kind, text := decodeFrame(data); c.Packet(kind, text) },
		OnMonitorSettings: func(m aea.MonitorSettings) {
			c.Settings(fmt.Sprintf("MONITOR=%s MCON=%s HEADERLN=%s UNPROTO=%s", m.Monitor, m.Connected, m.HeaderLine, m.Unproto))
		},
	})
	return runReceiver(ctx, c, func() error { return s.Run(ctx) })
}

func runReceiver(ctx context.Context, c *core.Core, run func() error) func() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := run(); err != nil && ctx.Err() == nil {
			c.SetInitError(err.Error())
			log.Printf("Empfang beendet: %v", err)
		}
		c.HardwareState("stopped")
	}()
	return func() { <-done }
}
