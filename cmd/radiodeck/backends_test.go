package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"radiodeck/internal/aeaserial"
	"radiodeck/internal/ax25"
	"radiodeck/internal/core"
	"radiodeck/internal/station"
)

func TestHardwareConfiguration(t *testing.T) {
	cfg := config{backend: "simulation", listen: "127.0.0.1:8080", device: "unused", baud: 9600, mycall: "TEST", profile: "native-ax25", kiss: "127.0.0.1:8001"}
	s, err := cfg.station()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status := s.Snapshot()
	if status.Hardware.ID != station.Simulation || len(status.Options) != 3 || status.MYCALL != "TEST" {
		t.Fatal(status)
	}
	for _, addr := range []string{"", "127.0.0.1:0", "example.org:8001", "192.0.2.1:8001", "127.0.0.1:8001/path"} {
		cfg.kiss = addr
		if cfg.direWolf().Unavailable == "" {
			t.Fatal(addr)
		}
	}
	if !aeaserial.Supported() {
		t.Skip("serial support requires Linux")
	}
	for _, profile := range []string{"native-ax25", "rawhdlc", "ax25-mbx"} {
		cfg.profile = profile
		b := cfg.pk232()
		if b.Unavailable != "" || b.Controls != (profile == "native-ax25") {
			t.Fatal(b.Hardware)
		}
	}
	cfg.backend = "auto"
	cfg.profile = "invalid"
	if cfg.pk232().Unavailable == "" {
		t.Fatal("invalid AEA profile")
	}
	cfg.profile = "native-ax25"
	cfg.listen = "192.168.178.39:8767"
 if b:=cfg.pk232(); b.Unavailable!="" {t.Fatal(b.Unavailable)}
 cfg.listen = "0.0.0.0:8080"
	if _, err := cfg.station(); err == nil {
		t.Fatal("native control exposed")
	}
	cfg.device = ""
	if cfg.pk232().Unavailable == "" {
		t.Fatal("missing serial device")
	}
}

func TestHardwareAPIReceivesWithoutWriting(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(3 * time.Second))
	cfg := config{kiss: "127.0.0.1:8001"}
	b := cfg.direWolf()
	b.Start = func(ctx context.Context, c *core.Core) func() {
		return startDireWolf(ctx, c, cfg.kiss, func(_ context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != cfg.kiss {
				return nil, errors.New("unexpected target")
			}
			return host, nil
		})
	}
	s, err := station.New("TEST", station.Simulation, cfg.pk232(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := handler(s, nil)
	post := func(req station.Request, want int) {
		t.Helper()
		body, _ := json.Marshal(req)
		r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
	}
	get := func() station.Status {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/status", nil))
		var status station.Status
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	initial := get()
	req := station.Request{Action: "hardware", Text: "digirig", Session: initial.Session}
	post(req, 409)
	req.Confirm = true
	post(req, 204)
	post(req, 412)
	next := get()
	if next.Hardware.ID != "digirig" || next.Hardware.Controls {
		t.Fatal(next)
	}
	post(station.Request{Session: next.Session, Action: "tnc-mode", Text: "tx", Confirm: true}, 400)
	post(station.Request{Session: next.Session, Action: "send", Text: "test"}, 400)
	changes, cancel := s.Subscribe()
	defer cancel()
	src, _ := ax25.ParseAddress("TEST")
	dst, _ := ax25.ParseAddress("APRS")
	f, _ := ax25.NewUIFrame(src, dst, nil, []byte("Hallo"))
	raw, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = peer.Write(append(append([]byte{0xc0, 0x20}, raw...), 0xc0)); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for get().RX == 0 {
		select {
		case <-changes:
		case <-deadline:
			t.Fatal("no frame")
		}
	}
	got := get()
	line := got.Events[len(got.Events)-1]
	if got.RX != 1 || got.TX != 0 || got.TNCState != "connected" || line.Kind != "ui" || !strings.Contains(line.Text, "KISS 2 · TEST>APRS [UI PID F0] Hallo") {
		t.Fatal(got)
	}
	post(station.Request{Session: next.Session, Action: "hardware", Text: "simulation", Confirm: true}, 204)
	if n, err := peer.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("KISS write or connection left open: %d %v", n, err)
	}
	if get().RX != 0 || get().Hardware.ID != "simulation" {
		t.Fatal(get())
	}
}

func TestReceiverFailureAndRetry(t *testing.T) {
	cfg := config{kiss: "127.0.0.1:8001"}
	b := cfg.direWolf()
	b.Start = func(ctx context.Context, c *core.Core) func() {
		return startDireWolf(ctx, c, cfg.kiss, func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("synthetic failure") })
	}
	s, err := station.New("TEST", "digirig", b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	changes, cancel := s.Subscribe()
	defer cancel()
	deadline := time.After(time.Second)
	for s.Snapshot().TNCState != "stopped" {
		select {
		case <-changes:
		case <-deadline:
			t.Fatal("receiver failed to stop")
		}
	}
	st := s.Snapshot()
	if st.InitError != "synthetic failure" || st.Hardware.Controls {
		t.Fatal(st)
	}
	if err := s.Execute(station.Request{Action: "hardware", Text: "digirig", Session: st.Session, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Session == st.Session {
		t.Fatal("no new session")
	}
}
