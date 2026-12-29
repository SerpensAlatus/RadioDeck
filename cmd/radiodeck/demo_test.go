package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"radiodeck/internal/station"
)

func TestDemoSimulationOnly(t *testing.T) {
	cfg := config{demo: true, backend: "simulation", mycall: "TEST", kiss: "127.0.0.1:8001"}
	s, err := cfg.station()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st := s.Snapshot()
	if !st.Demo || st.Hardware.ID != station.Simulation || len(st.Options) != 1 || st.Options[0].ID != station.Simulation || st.RX == 0 || st.TX != 0 {
		t.Fatalf("unexpected demo hardware or counters: %v RX=%d TX=%d", st.Options, st.RX, st.TX)
	}
	for _, id := range []string{"pk232", "digirig"} {
		if err := s.Execute(station.Request{Session: st.Session, Action: "hardware", Text: id, Confirm: true}); err == nil {
			t.Fatalf("demo allowed switch to %s", id)
		}
	}
	for _, bad := range []config{
		{backend: "pk232"}, {backend: "digirig"}, {backend: "auto", device: "fake-device"},
		{backend: "simulation", net: networkConfig{file: "nodes.json"}},
		{backend: "simulation", net: networkConfig{fbb: "127.0.0.1:8011"}},
		{backend: "simulation", net: networkConfig{connect: true}},
	} {
		bad.demo = true
		if other, err := bad.station(); err == nil {
			other.Close()
			t.Fatalf("unsafe configuration accepted: %+v", bad)
		}
	}
}

func TestDemoLocalAccess(t *testing.T) {
	h := demoLAN(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for addr, code := range map[string]int{
		"127.0.0.1:443": 204, "[::1]:80": 204, "192.168.10.11:2345": 204,
		"203.0.113.1:123": 403, "[2001:db8::1]:123": 403, "": 403,
	} {
		req := httptest.NewRequest("GET", "/api/status", nil)
		req.RemoteAddr = addr
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != code {
			t.Errorf("%s: got %d, want %d", addr, w.Code, code)
		}
	}
}
