package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"radiodeck/internal/network"
)

func TestNetworkAPI(t *testing.T) {
	cfg := networkConfig{file: filepath.Join(t.TempDir(), "nodes.json")}
	manager, err := cfg.open("127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	s := testStation(t)
	h := handler(s, manager)
	do := func(method, path, body, origin string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if !strings.Contains(do("GET", "/", "", "", 200), `id="networkTab"`) {
		t.Fatal("missing network tab")
	}
	do("GET", "/network.js", "", "", 200)
	var initial network.Status
	if err := json.Unmarshal([]byte(do("GET", "/api/network", "", "", 200)), &initial); err != nil {
		t.Fatal(err)
	}
	save := `{"action":"save","revision":"` + initial.Revision + `","node":{"call":"N0LAB","kind":"netrom"}}`
	do("POST", "/api/network", save, "http://other.invalid", 403)
	do("POST", "/api/network", save+"{}", "", 400)
	do("POST", "/api/network", save, "", 200)
	do("POST", "/api/network", save, "", 409)
	st := manager.Snapshot()
	do("POST", "/api/network", `{"action":"connect","revision":"`+st.Revision+`","id":"N0LAB/netrom/0","confirm":true}`, "", 400)
	if len(st.Remotes) != 1 || st.Enabled || s.Snapshot().Hardware.ID != "simulation" {
		t.Fatal(st)
	}
	do("GET", "/api/status", "", "", 200)
}

func TestLinBPQConfigurationGuard(t *testing.T) {
	cfg := networkConfig{file: filepath.Join(t.TempDir(), "nodes.json"), connect: true}
	if _, err := cfg.open("127.0.0.1:8080"); err == nil {
		t.Fatal("missing FBBPORT")
	}
	cfg.fbb = "127.0.0.1:8011"
	if _, err := cfg.open("0.0.0.0:8080"); err == nil {
		t.Fatal("public control")
	}
	cfg.user = "deck"
	cfg.passwordFile = filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(cfg.passwordFile, []byte("secret\rVERSION"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.open("127.0.0.1:8080"); err == nil {
		t.Fatal("invalid credentials accepted")
	}
}
