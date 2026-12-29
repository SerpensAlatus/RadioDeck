package core

import (
	"context"
	"math/rand/v2"
	"time"
)

// DemoTraffic is only installed on a simulator with no hardware backends.
// Seed a minute of traffic so the activity display is useful on first load.
func (c *Core) DemoTraffic(ctx context.Context) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.simulated || c.status.Demo {
		panic("demo requires a fresh simulator")
	}
	c.status.Demo = true
	frames := []struct{ kind, text string }{
		{"ui", "DB0SIM-1>APRS,WIDE1-1 [UI PID F0] !5231.20N/01324.10E# Digital Node"},
		{"control", "DL0SIM-7>DB0SIM-1 [CTL 01] RR · N(R) 0"},
		{"monitor", "DB0NET-3>NODES NET/ROM · 4 Ziele über Port 2"},
		{"ui", "DL1LAB-9>APRS [UI PID F0] >Mobilstation QRV"},
		{"ui", "DB0SIM-2>QST [UI PID F0] Mailbox bereit · 3 Nachrichten"},
		{"control", "DB0SIM-1>DL0SIM-7 [CTL 63] UA"},
		{"ui", "DL2LAB>BEACON [UI PID F0] CQ Packet Radio · JO62"},
		{"monitor", "DL0SIM-7>DB0NET-3 AX.25 · Link aufgebaut"},
		{"ui", "DB0WX-4>WX [UI PID F0] 12.8 °C · 1014 hPa · Wind NW"},
	}
	now := time.Now().UTC()
	c.status.Events[0].Time = now.Add(-time.Minute)
	i := 0
	burst := func(at time.Time) {
		for range 1 + rand.IntN(4) {
			f := frames[i%len(frames)]
			c.addAt(at, 0, f.kind, f.text)
			i++
		}
	}
	for t := now.Add(-59 * time.Second); t.Before(now); t = t.Add(time.Duration(1+rand.IntN(4)) * time.Second) {
		burst(t)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case at := <-time.After(time.Duration(850+rand.IntN(2800)) * time.Millisecond):
				c.mu.Lock()
				if c.status.Demo && c.status.TNCMode != "standalone" {
					burst(at.UTC())
				}
				c.mu.Unlock()
			}
		}
	}()
	return func() { <-done }
}
