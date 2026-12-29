// Package core holds the hardware-independent application state.
package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const Version = "0.1.6-alpha.1"

type Event struct {
	Time    time.Time `json:"time"`
	Channel int       `json:"channel"`
	Kind    string    `json:"kind"`
	Text    string    `json:"text"`
}
type Channel struct {
	ID          int    `json:"id"`
	Peer        string `json:"peer"`
	Connected   bool   `json:"connected"`
	State       string `json:"state"`
	Direction   string `json:"direction,omitempty"`
	Outstanding int    `json:"outstanding"`
}
type Status struct {
	Started         time.Time    `json:"started"`
	Now             time.Time    `json:"now"`
	Activity        [60]Activity `json:"activity"`
	Demo            bool         `json:"demo"`
	Version         string       `json:"version"`
	Driver          string       `json:"driver"`
	Mode            string       `json:"mode"`
	Channels        []Channel    `json:"channels"`
	Events          []Event      `json:"events"`
	RX              int          `json:"rx"`
	TX              int          `json:"tx"`
	TNCState        string       `json:"tnc_state"`
	Firmware        string       `json:"firmware"`
	MonitorSettings string       `json:"monitor_settings"`
	XMITOK          string       `json:"xmitok"`
	TNCMode         string       `json:"tnc_mode"`
	InitError       string       `json:"init_error"`
	MYCALL          string       `json:"mycall"`
}
type Core struct {
	mu               sync.Mutex
	status           Status
	subscribers      map[chan struct{}]struct{}
	simulated        bool
	native           func(context.Context, int, string, string) error
	lastNativeStatus [10]string
}

func New() *Core {
	c := &Core{}
	c.Reset("Simulation", "N0CALL", true)
	return c
}

// Reset is called after the previous driver has stopped. Subscribers and the
// operator's application mode survive, radio state belongs to one session only.
func (c *Core) Reset(driver, call string, simulated bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	mode := c.status.Mode
	if mode == "" {
		mode = "normal"
	}
	c.simulated = simulated
	c.native = nil
	c.lastNativeStatus = [10]string{}
	c.status = Status{
		Started: time.Now().UTC(), Version: Version, Driver: driver, Mode: mode, MYCALL: call,
		Channels: make([]Channel, 10), TNCMode: "unknown", XMITOK: "unbekannt",
	}
	for i := range c.status.Channels {
		c.status.Channels[i].ID = i
	}
	if simulated {
		c.status.TNCMode = "rx"
		c.add(0, "system", "Simulation gestartet – keine Verbindung zur Hardware")
	} else {
		c.status.TNCState = "opening"
		c.add(0, "system", "Treiber: "+driver)
	}
}
func (c *Core) add(ch int, kind, text string) {
	c.addAt(time.Now().UTC(), ch, kind, text)
}

func (c *Core) addAt(at time.Time, ch int, kind, text string) {
	c.count(at, kind)
	for ch := range c.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	c.status.Events = append(c.status.Events, Event{at, ch, kind, text})
	if len(c.status.Events) > 200 {
		c.status.Events = c.status.Events[len(c.status.Events)-200:]
	}
}
func (c *Core) Snapshot() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.status
	s.Now = time.Now().UTC()
	s.Channels = append([]Channel(nil), s.Channels...)
	s.Events = append([]Event{}, s.Events...)
	return s
}
func (c *Core) Mode(mode string) error {
	if mode != "normal" && mode != "emergency" {
		return errors.New("ungültiger Modus")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.Mode = mode
	c.add(0, "system", "Betriebsmodus: "+mode)
	return nil
}
func (c *Core) Action(ch int, action, text string) error {
	c.mu.Lock()
	native := c.native
	if native != nil {
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return native(ctx, ch, action, text)
	}
	defer c.mu.Unlock()
	if !c.simulated {
		return errors.New("Dieser Treiber unterstützt nur Empfang")
	}
	if ch < 0 || ch >= len(c.status.Channels) {
		return errors.New("ungültiger Kanal")
	}
	text = strings.TrimSpace(text)
	if len(text) > 330 {
		return errors.New("Text zu lang")
	}
	channel := &c.status.Channels[ch]
	if c.status.TNCMode != "tx" {
		return errors.New("Simulator ist nicht im TX ENABLE")
	}
	switch action {
	case "connect":
		if channel.Connected || text == "" {
			return errors.New("Kanal belegt oder Rufzeichen fehlt")
		}
		channel.Peer = text
		channel.Connected = true
		c.add(ch, "link", "Simuliert verbunden mit "+text)
	case "disconnect":
		if !channel.Connected {
			return errors.New("Kanal nicht verbunden")
		}
		channel.Connected = false
		channel.Peer = ""
		c.add(ch, "link", "Simuliert getrennt")
	case "send":
		if !channel.Connected || text == "" {
			return errors.New("Verbindung oder Text fehlt")
		}
		c.add(ch, "tx", text)
		c.add(ch, "rx", "Simulation: "+text)
	default:
		return errors.New("unbekannte Aktion")
	}
	return nil
}

// Subscribe signals state changes without blocking the serial reader.
func (c *Core) Subscribe() (<-chan struct{}, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subscribers == nil {
		c.subscribers = make(map[chan struct{}]struct{})
	}
	ch := make(chan struct{}, 1)
	c.subscribers[ch] = struct{}{}
	return ch, func() { c.mu.Lock(); delete(c.subscribers, ch); c.mu.Unlock() }
}
func (c *Core) Record(kind, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.add(0, kind, text)
}

func (c *Core) HardwareState(state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.TNCState = state
	c.add(0, "system", c.status.Driver+": "+state)
}
func (c *Core) HardwareReady(firmware string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.Firmware = firmware
	c.add(0, "system", "AEA bereit · Firmware "+firmware)
}
func (c *Core) Settings(value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.MonitorSettings = value
	c.add(0, "system", "TNC-Konfiguration: "+value)
}
func (c *Core) Packet(kind, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.add(0, kind, text)
}

func (c *Core) SetNativeAction(fn func(context.Context, int, string, string) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.native = fn
}
func (c *Core) NativeEvent(ch int, kind, text string, outstanding int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch < 0 || ch >= len(c.status.Channels) {
		return
	}
	channel := &c.status.Channels[ch]
	switch kind {
	case "connecting":
		channel.Direction = "outbound"
		c.lastNativeStatus[ch] = ""
	case "status":
		if c.lastNativeStatus[ch] == text {
			return
		}
		c.lastNativeStatus[ch] = text
		if len(text) >= 5 && text[0] >= 0x30 && text[0] <= 0x3f {
			n := int(text[0]-0x30) + 1
			if n == 1 {
				channel.Direction = ""
			} else if n >= 5 && channel.Direction == "" &&
                ((channel.State != "" && channel.State != "unbekannt") ||
                    (c.status.TNCMode == "tx" && c.status.XMITOK == "ON")) {
                // In an explicitly armed session the first confirmed CO can
                // already be connected. Local connects record outbound first.
				channel.Direction = "inbound"
			}
			channel.State = fmt.Sprintf("S%02d", n)
			channel.Connected = n >= 5
			channel.Outstanding = outstanding
			channel.Peer = strings.TrimSpace(text[5:])
			if n == 1 {
				channel.Peer = ""
			}
			text = fmt.Sprintf("%s %s · %d offen", channel.State, channel.Peer, outstanding)
		}
	case "tnc_mode":
		c.status.TNCMode = text
		if text == "standalone" {
			c.status.TNCMode = "transition"
		}
		if text == "rx" {
			c.status.XMITOK = "OFF"
		} else if text == "tx" {
			c.status.XMITOK = "ON"
		} else {
			c.status.XMITOK = "unbekannt"
		}
	case "error":
		c.status.InitError = text
	case "offline":
		c.status.MonitorSettings = ""
		c.status.XMITOK = "unbekannt"
		c.status.TNCMode = "unknown"
		c.lastNativeStatus = [10]string{}
		for i := range c.status.Channels {
			c.status.Channels[i].State = "unbekannt"
			c.status.Channels[i].Direction = ""
			c.status.Channels[i].Connected = false
			c.status.Channels[i].Peer = ""
			c.status.Channels[i].Outstanding = 0
		}
	}
	c.add(ch, kind, text)
}

func (c *Core) SetInitError(err string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.InitError = err
	if err != "" {
		c.add(0, "system", err)
	}
}
func (c *Core) Released() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.TNCState = "freigegeben"
	c.status.TNCMode = "standalone"
	c.status.XMITOK = "unbekannt"
	c.add(0, "system", "Schnittstelle freigegeben; autonomer TNC-Zustand nicht überwacht")
}
func (c *Core) TNCMode(mode string, confirm bool) error {
	if mode != "rx" && mode != "tx" && mode != "standalone" {
		return errors.New("Ungültiger TNC-Modus")
	}
	c.mu.Lock()
	fn := c.native
	sim := c.simulated
	if sim {
		if !confirm && (mode == "standalone" || (c.status.TNCMode == "tx" && mode == "rx")) {
			for _, ch := range c.status.Channels {
				if ch.Connected {
					c.mu.Unlock()
					return errors.New("Aktive Verbindungen: Bestätigung erforderlich")
				}
			}
		}
		c.status.TNCMode = mode
		c.add(0, "system", "Simulierter TNC-Modus: "+mode)
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	if fn == nil {
		return errors.New("TNC-Modus für diesen Treiber nicht verfügbar")
	}
	if confirm {
		mode += ":confirm"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return fn(ctx, 0, "tnc-mode", mode)
}
