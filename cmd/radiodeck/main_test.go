package main

import (
	"net/http"
	"net/http/httptest"
	"radiodeck/internal/station"
	"strings"
	"testing"
)

func TestAPIAndUI(t *testing.T) {
	h := handler(testStation(t), nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{{"GET", "/", "", 200}, {"GET", "/app.js", "", 200}, {"GET", "/style.css", "", 200}, {"GET", "/api/status", "", 200}, {"POST", "/api/action", `{"action":"tnc-mode","text":"tx"}`, 204}, {"POST", "/api/action", `{"action":"connect","channel":1,"text":"TEST"}`, 204}, {"POST", "/api/action", `{"action":"mode","text":"emergency"}`, 204}, {"POST", "/api/action", `{"action":"send","channel":1,"text":"Hallo"}`, 204}, {"POST", "/api/action", `{"action":"send","channel":99}`, 400}, {"GET", "/api/action", "", 405}} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		w := httptest.NewRecorder()
		if tc.method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if !strings.Contains(w.Body.String(), `"peer":"TEST"`) || !strings.Contains(w.Body.String(), `"mode":"emergency"`) {
		t.Fatal(w.Body.String())
	}
}

func TestActionRejectsCrossOriginAndWrongContentType(t *testing.T) {
	h := handler(testStation(t), nil)
	for _, tc := range []struct {
		content, origin string
		want            int
	}{{"text/plain", "", 415}, {"application/json", "http://example.invalid", 403}} {
		r := httptest.NewRequest("POST", "http://localhost/api/action", strings.NewReader(`{"action":"connect","channel":1,"text":"TEST"}`))
		r.Header.Set("Content-Type", tc.content)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("status %d", w.Code)
		}
	}
}

func TestTNCModeConfirmationResponse(t *testing.T) {
	c := testStation(t)
	if err := c.Execute(station.Request{Action: "tnc-mode", Text: "tx"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(station.Request{Action: "connect", Channel: 1, Text: "TEST"}); err != nil {
		t.Fatal(err)
	}
	h := handler(c, nil)
	r := httptest.NewRequest("POST", "/api/action", strings.NewReader(`{"action":"tnc-mode","text":"rx"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 409 {
		t.Fatalf("want confirmation, got %d: %s", w.Code, w.Body.String())
	}
	if c.Snapshot().TNCMode != "tx" {
		t.Fatal("mode changed without confirmation")
	}
	r = httptest.NewRequest("POST", "/api/action", strings.NewReader(`{"action":"tnc-mode","text":"rx","confirm":true}`))
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 || c.Snapshot().TNCMode != "rx" {
		t.Fatalf("confirmation: %d", w.Code)
	}
}

func testStation(t *testing.T) *station.Station {
	t.Helper()
	c, err := (config{listen: "127.0.0.1:8080", backend: "auto", profile: "native-ax25", mycall: "N0CALL", kiss: "127.0.0.1:8001"}).station()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}
