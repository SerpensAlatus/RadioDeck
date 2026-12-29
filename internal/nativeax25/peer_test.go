package nativeax25

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestPeerAddress(t *testing.T) {
	for _, v := range []string{"", "DL1ABC", "DL1ABC-0", "DL1ABC-16", "DL1ABC-7 VIA TEST", "DL1ABC-1\r", "DL1ABC-1", "DL1ABC-01"} {
		if ValidatePeer("DL1ABC-1", v) == nil {
			t.Errorf("accepted %q", v)
		}
	}
	if err := ValidatePeer("DL1ABC", "DL1ABC-15"); err != nil {
		t.Fatal(err)
	}
}

func TestPeerGuard(t *testing.T) {
	for _, test := range []string{"speed", "filter", "unexpected-on", "beacon", "status", "peer"} {
		t.Run(test, func(t *testing.T) {
			host, peer := net.Pipe()
			defer peer.Close()
			defer host.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			ev := make(chan incoming)
			go reader(ctx, host, ev)
			c := conn{s: New(Config{AllowTX: true, Peer: "TEST-7", MYCALL: "TEST", Timeout: time.Second}), p: host, events: ev, mode: "rx"}
			done := make(chan error, 1)
			go func() {
				if test == "peer" || test == "status" {
					c.mode = "tx"
					done <- c.perform(ctx, action{channel: 0, kind: "send", text: "test"})
					return
				}
				done <- c.switchMode(ctx, "tx:confirm")
			}()
			query := func(answers ...string) {
				for _, v := range answers {
					exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
				}
			}
			if test == "peer" {
				exchange(t, peer, "\x01@CO\x17", "\x01@CO41000TEST-2\x17")
			} else if test == "status" {
				exchange(t, peer, "\x01@CO\x17", "\x01OCO\x0a\x17")
			} else {
				idleChannels(t, peer)
				query("XON")
				switch test {
				case "speed":
					query("HB300")
				case "beacon":
					query("HB1200", "AVY", "MLTEST", "BEE 90")
				case "filter", "unexpected-on":
					query("HB1200", "AVY", "MLTEST", "BEE 0", "HIN", "RLN", "DFNONE", "CMN", "MVN", "CFNONE")
					exchange(t, peer, "\x01OCFYES TEST-7\x17", "\x01OCF\x00\x17")
					if test == "filter" {
						query("CFALL")
					} else {
						query("CFYES TEST-7", "XOY")
						exchange(t, peer, "\x01OXON\x17", "\x01OXO\x00\x17")
						query("XON")
					}
				}
			}
			if err := <-done; err == nil || strings.Contains(err.Error(), "deadline") || ctx.Err() != nil {
				t.Fatalf("expected immediate rejection, got %v", err)
			}
		})
	}
}

func TestOpenBBSArmAndDisarm(t *testing.T) {
 host, peer := net.Pipe()
 defer host.Close()
 defer peer.Close()
 ctx,cancel:=context.WithTimeout(t.Context(), 5*time.Second)
 defer cancel()
 ev:=make(chan incoming)
 go reader(ctx,host,ev)
 c:=conn{s:New(Config{AllowTX:true,OpenBBS:true,MYCALL:"TEST",Timeout:time.Second}),p:host,events:ev,mode:"rx"}
 done:=make(chan error,1)
 query:=func(answers ...string) {
  t.Helper()
  for _,v:=range answers { exchange(t,peer,"\x01O"+v[:2]+"\x17","\x01O"+v+"\x17") }
 }
 set:=func(v string) {t.Helper(); exchange(t,peer,"\x01O"+v+"\x17","\x01O"+v[:2]+"\x00\x17");query(v)}
 go func(){done<-c.switchMode(ctx,"tx:confirm")}()
 idleChannels(t,peer)
 query("XON","HB1200","AVY","MLTEST","BEE 0","HIN","RLN","DFNONE","CMN","MVN","CFNONE")
 set("CFALL")
 query("XON")
 set("XOY")
 if err:=<-done;err!=nil {t.Fatal(err)}
 // Two different stations, without a required SSID or an allowlist.
 for _,call:=range []string{"DG3GMS","TEST-2"} {
  go func(){done<-c.perform(ctx,action{channel:0,kind:"connect",text:call})}()
  exchange(t,peer,"\x01@CO\x17","\x01@CO00000\x17")
  exchange(t,peer,"\x01@CO"+call+"\x17","\x01OCO\x00\x17")
  exchange(t,peer,"\x01@CO\x17","\x01@CO11000"+call+"\x17")
  if err:=<-done;err!=nil {t.Fatal(err)}
 }
 go func(){done<-c.switchMode(ctx,"rx")}()
 query("XOY")
 set("XON")
 query("CFALL")
 set("CFNONE")
 if err:=<-done;err!=nil {t.Fatal(err)}
}
