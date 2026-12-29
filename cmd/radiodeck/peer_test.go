package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"radiodeck/internal/aea"
	"radiodeck/internal/core"
	"radiodeck/internal/station"
)

// Exercise the browser API, station guards and actual host byte stream for
// both roles. There is no physical serial port or network listener.
func TestDirectPeerTerminal(t *testing.T) {
	for _, role := range []string{"incoming", "outgoing"} {
		t.Run(role, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const remote = "N0CALL-7"
				host, tnc := net.Pipe()
				defer tnc.Close()
				ready := make(chan error, 1)
				b := station.Backend{Hardware: station.Hardware{ID: "pk232", Controls: true, TXAllowed: true, Peer: remote}, Start: func(ctx context.Context, c *core.Core) func() {
					m := &nativeManager{lifetime: ctx, core: c, allowTX: true, call: "N0CALL", peer: remote, open: func(context.Context) (aea.Port, error) { return host, nil }}
					c.SetNativeAction(m.action)
					go func() { ready <- m.start(ctx) }()
					return func() { <-m.current.done }
				}}
				s, err := station.New("N0CALL", "pk232", b)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				api := handler(s, nil)
				request := func(action, text string, confirm bool) <-chan int {
					body, _ := json.Marshal(station.Request{Session: s.Snapshot().Session, Channel: 3, Action: action, Text: text, Confirm: confirm})
					done := make(chan int, 1)
					go func() {
						req := httptest.NewRequest("POST", "/api/action", bytes.NewReader(body))
						req.Header.Set("Content-Type", "application/json")
						resp := httptest.NewRecorder()
						api.ServeHTTP(resp, req)
						done <- resp.Code
					}()
					return done
				}
				ok := func(done <-chan int) {
					t.Helper()
					if code := <-done; code != 204 {
						t.Fatalf("HTTP %d", code)
					}
				}
				x := func(q, a string) { t.Helper(); hostExchange(t, tnc, "\x01"+q+"\x17", "\x01"+a+"\x17") }
				query := func(answers ...string) {
					t.Helper()
					for _, a := range answers {
						x("O"+a[:2], "O"+a)
					}
				}
				set := func(cmd string) { t.Helper(); x("O"+cmd, "O"+cmd[:2]+"\x00"); query(cmd) }
				idle := func() {
					t.Helper()
					for i := range 10 {
						q := string(rune(0x40+i)) + "CO"
						x(q, q+"00000")
					}
				}
				query("OPPA", "KI$00", "RWN", "HO$03", "XON", "HPY", "MLN0CALL")
				idle()
				query("XON", "BEE 0", "HIN", "RLN", "DFNONE", "CFNONE", "HB300")
				set("HB1200")
				query("AVN")
				set("AVY")
				query("CMY")
				set("CMN")
				query("MVY")
				set("MVN")
				query("MN1")
				set("MN6")
				query("MC0")
				set("MC6")
				query("XON")
				if err := <-ready; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if st := s.Snapshot(); st.XMITOK != "OFF" || !strings.Contains(st.MonitorSettings, "HBAUD 1200") {
					t.Fatal(st.MonitorSettings)
				}
				if <-request("arm", "", false) != 400 || <-request("connect", remote, false) != 400 {
					t.Fatal("unconfirmed action")
				}
				arm := request("arm", "", true)
				idle()
				query("XON", "HB1200", "AVY", "MLN0CALL", "BEE 0", "HIN", "RLN", "DFNONE", "CMN", "MVN", "CFNONE")
				set("CFYES " + remote)
				query("XON")
				set("XOY")
				ok(arm)
				if <-request("tnc-mode", "standalone", true) != 400 {
					t.Fatal("standalone bypass")
				}
				wrong := request("connect", "TEST-2", false)
				x("CCO", "CCO00000")
				if <-wrong != 400 {
					t.Fatal("wrong peer allowed")
				}
				direction := "inbound"
				if role == "outgoing" {
					direction = "outbound"
					conn := request("connect", remote, false)
					x("CCO", "CCO00000")
					x("CCO"+remote, "OCO\x00")
					x("CCO", "CCO11000"+remote)
					ok(conn)
					if s.Snapshot().Channels[3].Connected {
						t.Fatal("command ACK mistaken for link")
					}
				}
				x("OGG", "S*** CONNECTED to "+remote)
				x("CCO", "CCO41000"+remote)
				x("OGG", "3Hallo RadioDeck\r")
				synctest.Wait()
				if ch := s.Snapshot().Channels[3]; !ch.Connected || ch.Direction != direction || ch.Peer != remote {
					t.Fatal(ch)
				}
				msg := request("send", "Grüße", false)
				x("CCO", "CCO41000"+remote)
				hostExchange(t, tnc, "\x01#Grüße\r\x17", "")
				x("OGG", "_XX\x00")
				ok(msg)
				st := s.Snapshot()
				if st.RX != 1 || st.TX != 1 {
					t.Fatal(st.RX, st.TX)
				}
				seen := map[string]string{}
				for _, e := range st.Events {
					if e.Channel == 3 {
						seen[e.Kind] = e.Text
					}
				}
				if seen["rx"] != "Hallo RadioDeck\r" || seen["tx"] != "Grüße" {
					t.Fatal(seen)
				}
				if role == "outgoing" {
					disc := request("disconnect", "", false)
					x("CCO", "CCO41000"+remote)
					x("CDI", "ODI\x00")
					x("CCO", "CCO00000")
					ok(disc)
				} else {
					x("OGG", "S*** DISCONNECTED")
					x("CCO", "CCO00000")
					x("OGG", "OGG\x00")
				}
				synctest.Wait()
				if ch := s.Snapshot().Channels[3]; ch.Connected || ch.Direction != "" || ch.State != "S01" {
					t.Fatal(ch)
				}
				stop := request("disarm", "", false)
				query("XOY")
				set("XON")
				query("CFYES " + remote)
				set("CFNONE")
				ok(stop)
				if st := s.Snapshot(); st.XMITOK != "OFF" || st.TNCMode != "rx" {
					t.Fatal(st.XMITOK)
				}
			})
		})
	}
}

func TestPeerConfiguration(t *testing.T) {
	cfg := config{backend: "pk232", profile: "native-ax25", listen: "127.0.0.1:8767", peer: "TEST-7", mycall: "TEST", device: "", baud: 9600}
	if b := cfg.pk232(); b.Peer != cfg.peer || b.TXAllowed {
		t.Fatal(b.Hardware)
	}
	for _, mutate := range []func(*config){
		func(c *config) { c.demo = true },
		func(c *config) { c.net.connect = true },
		func(c *config) { c.net.fbb = "127.0.0.1:8011" },
		func(c *config) { c.backend = "simulation" },
		func(c *config) { c.profile = "rawhdlc" },
	} {
		c := cfg
		mutate(&c)
		if s, err := c.station(); err == nil {
			s.Close()
			t.Fatal("incompatible config allowed")
		} else if !strings.Contains(err.Error(), "-ax25-peer") {
			t.Fatal(err)
		}
	}
}
