// Package station owns the active hardware session and serializes changes
// against terminal actions. Device paths and dial targets stay server-side.
package station

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"sync"

	"radiodeck/internal/core"
)

const Simulation = "simulation"

// Capabilities describe what the selected driver actually supports.
// Unsupported measurements must not be presented as zero or guessed.
type Capabilities struct {
 PacketMonitor bool `json:"packet_monitor"`
 ConnectedAX25 bool `json:"connected_ax25"`
 Mailbox bool `json:"mailbox"`
 FileTransfer bool `json:"file_transfer"`
 Battery bool `json:"battery"`
 ExternalPower bool `json:"external_power"`
 SignalStrength bool `json:"signal_strength"`
 GPS bool `json:"gps"`
}

type Hardware struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Detail      string `json:"detail"`
	Audio       string `json:"audio"`
	PTT         string `json:"ptt"`
	Controls    bool   `json:"controls"`
	Peer        string `json:"ax25_peer,omitempty"`
 OpenBBS bool `json:"bbs_open,omitempty"`
	TXAllowed   bool   `json:"tx_allowed"`
	Unavailable string `json:"unavailable,omitempty"`
 Capabilities Capabilities `json:"capabilities"`
}

// Start installs the action handler and starts I/O asynchronously. Its return
// function waits for all resources and callbacks to finish after cancellation.
type Backend struct {
	Hardware
	Driver string // optional legacy status name
	Start  func(context.Context, *core.Core) (wait func())
}

type Status struct {
	core.Status
	Hardware Hardware   `json:"hardware"`
	Options  []Hardware `json:"hardware_options"`
	Session  string     `json:"session"`
}

type Request struct {
	Action  string `json:"action"`
	Text    string `json:"text"`
	Channel int    `json:"channel"`
	Confirm bool   `json:"confirm"`
	Session string `json:"session"`
}

var (
	ErrStale   = errors.New("Hardware wurde gewechselt. Bitte Stationsstatus prüfen")
	ErrConfirm = errors.New("Hardwarewechsel erfordert Bestätigung")
)

type Station struct {
	mu       sync.RWMutex
	core     *core.Core
	call     string
	backends map[string]Backend
	options  []Hardware
	active   Hardware
	session  string
	switched bool
	stop     func()
}

func New(call, initial string, backends ...Backend) (*Station, error) {
	s := &Station{core: core.New(), call: call, backends: make(map[string]Backend)}
	sim := Backend{Hardware: Hardware{
		ID: Simulation, Label: "Simulation", Detail: "Ohne Hardware und HF-Aussendung",
		Audio: "Aus", PTT: "Simuliert", Controls: true,
 Capabilities: Capabilities{PacketMonitor:true, ConnectedAX25:true},
	}}
	for _, b := range append([]Backend{sim}, backends...) {
		if _, exists := s.backends[b.ID]; exists || b.ID == "" || (b.ID != Simulation && b.Unavailable == "" && b.Start == nil) {
			return nil, fmt.Errorf("ungültiger Treiber %q", b.ID)
		}
		s.backends[b.ID] = b
		s.options = append(s.options, b.Hardware)
	}
	b, err := s.lookup(initial)
	if err != nil {
		return nil, err
	}
	s.activate(b)
	return s, nil
}

func (s *Station) lookup(id string) (Backend, error) {
	b, ok := s.backends[id]
	if !ok {
		return Backend{}, errors.New("Unbekannte Hardware")
	}
	if b.Unavailable != "" {
		return Backend{}, errors.New(b.Unavailable)
	}
	return b, nil
}

func (s *Station) activate(b Backend) {
	driver := b.Driver
	if driver == "" {
		driver = b.Label
	}
	s.core.Reset(driver, s.call, b.ID == Simulation)
	s.active = b.Hardware
	s.session = rand.Text()
	s.stop = func() {}
	if b.Start != nil {
		ctx, cancel := context.WithCancel(context.Background())
		wait := b.Start(ctx, s.core)
		s.stop = func() {
			cancel()
			wait()
		}
	}
}

func (s *Station) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		if s.active.ID == "pk232" && s.core.Snapshot().TNCMode == "tx" {
			if err := s.core.TNCMode("rx", true); err != nil {
				log.Printf("DISARM beim Beenden fehlgeschlagen, XMITOK unbekannt: %v", err)
			}
		}
		s.stop()
		s.stop = nil
	}
}

func (s *Station) Snapshot() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Status{s.core.Snapshot(), s.active, append([]Hardware(nil), s.options...), s.session}
}

func (s *Station) Subscribe() (<-chan struct{}, func()) {
	return s.core.Subscribe()
}

func (s *Station) Execute(r Request) error {
	if r.Action == "hardware" {
		s.mu.Lock()
		defer s.mu.Unlock()
	} else {
		s.mu.RLock()
		defer s.mu.RUnlock()
	}
	if s.stop == nil {
		return errors.New("Station beendet")
	}
	// Legacy clients may control the original driver only. A stale browser
	// must never route a simulated action to a newly selected real TNC.
	if (s.active.ID == "pk232" || r.Session != "" || s.switched || r.Action == "hardware") && r.Session != s.session {
		return ErrStale
	}
	if !s.active.Controls && r.Action != "mode" && r.Action != "hardware" {
		return errors.New("Dieser Treiber unterstützt nur Empfang")
	}
	if s.active.ID == "pk232" && s.active.Controls {
		st := s.core.Snapshot()
		armed := s.active.TXAllowed && st.TNCState == "polling" && st.TNCMode == "tx" && st.XMITOK == "ON"
		switch r.Action {
		case "arm":
			if !s.active.TXAllowed || !r.Confirm || st.TNCState != "polling" || st.TNCMode != "rx" || st.XMITOK != "OFF" {
				return errors.New("ARM gesperrt oder nicht bestätigt")
			}
			return s.core.TNCMode("tx", true)
		case "disarm":
			if st.TNCState != "polling" {
				return errors.New("Keine Host-Sitzung, XMITOK unbekannt")
			}
			return s.core.TNCMode("rx", false)
		case "tnc-mode":
			if r.Text != "rx" && !(r.Text == "standalone" && s.active.Peer == "" && !s.active.OpenBBS && armed && r.Confirm) {
				return errors.New("Explizites ARM erforderlich, Standalone zusätzlich bestätigen")
			}
		case "connect", "disconnect", "send":
			if !armed {
				return errors.New("TX gesperrt, zuerst ARM bestätigen")
			}
		}
	}
	switch r.Action {
	case "hardware":
		return s.change(r.Text, r.Confirm)
	case "mode":
		return s.core.Mode(r.Text)
	case "tnc-mode":
		return s.core.TNCMode(r.Text, r.Confirm)
	case "connect", "disconnect", "send":
		return s.core.Action(r.Channel, r.Action, r.Text)
	default:
		return errors.New("Unbekannte Aktion")
	}
}

func (s *Station) change(id string, confirm bool) error {
	b, err := s.lookup(id)
	if err != nil {
		return err
	}
	state := s.core.Snapshot()
	if id == s.active.ID && state.TNCState != "stopped" {
		return nil
	}
	if s.active.Controls && s.active.ID != Simulation && state.TNCState != "stopped" && state.TNCMode != "standalone" {
		if state.TNCMode != "rx" {
			return errors.New("Vor dem Wechsel RX ONLY abwarten oder aktivieren")
		}
		for _, ch := range state.Channels {
			if ch.Connected || ch.Outstanding > 0 {
				return errors.New("Aktive Verbindung oder offene Pakete verhindern den Hardwarewechsel")
			}
		}
	}
	if !confirm {
		return ErrConfirm
	}
	s.stop()
	s.switched = true
	s.activate(b)
	return nil
}

// NewDemo intentionally has no serial, KISS or other backend to switch to.
func NewDemo(call string) (*Station, error) {
	s, err := New(call, Simulation)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	wait := s.core.DemoTraffic(ctx)
	s.stop = func() { cancel(); wait() }
	return s, nil
}
