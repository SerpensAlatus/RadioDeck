package aea

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestProfileSwitchBothDirections(t *testing.T) {
	for _, tc := range []struct{ name, initialHO, initialRW, initialHP, target, wantHO, wantRW string }{
		{"raw to native", "$01", "Y", "Y", "native-ax25", "$03", "N"},
		{"native to raw", "$03", "N", "N", "rawhdlc", "$01", "Y"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, peer := net.Pipe()
			defer host.Close()
			defer peer.Close()
			peer.SetDeadline(time.Now().Add(8 * time.Second))
			result := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
				defer cancel()
				result <- SwitchProfile(ctx, host, tc.target)
			}()
			command := func(req, reply string) { exchange(t, peer, "\x01O"+req+"\x17", "\x01O"+req[:2]+reply+"\x17") }
			terminal := func(req, reply string) { exchange(t, peer, req+"\r", reply+"\r\ncmd:") }
			for _, step := range []struct{ q, r string }{{"XO", "N"}, {"KI", "$00"}, {"OP", "PA"}, {"HO", tc.initialHO}, {"RW", tc.initialRW}, {"HP", tc.initialHP}} {
				command(step.q, step.r)
			}
			if tc.initialHO == "$03" {
				for n := 0; n < 10; n++ {
					ctl := string([]byte{byte(0x40 + n)})
					exchange(t, peer, "\x01"+ctl+"CO\x17", "\x01"+ctl+"CO00000\x17")
				}
			}
			exchange(t, peer, "\x01OHON\x17", "\x01?\x00\x10\x17\x17\r\ncmd:")
			for _, step := range []struct{ q, r string }{{"HOST", "HOST $00"}, {"XMITOK", "XMITOK OFF"}, {"KISS", "KISS $00"}, {"OPMODE", "OPMODE PACKET"}, {"EXPERT", "EXPERT ON"}} {
				terminal(step.q, step.r)
			}
			initialWord := "OFF"
			if tc.initialRW == "Y" {
				initialWord = "ON"
			}
			terminal("RAWHDLC", "RAWHDLC "+initialWord)
			initialHPWord := "OFF"
			if tc.initialHP == "Y" {
				initialHPWord = "ON"
			}
			terminal("HPOLL", "HPOLL "+initialHPWord)
			var status []string
			for n := 0; n < 10; n++ {
				status = append(status, fmt.Sprintf("Ch. %d - DISCONNECTED", n))
			}
			terminal("CSTATUS", strings.Join(status, "\r\n"))
			word := "OFF"
			if tc.wantRW == "Y" {
				word = "ON"
			}
			terminal("RAWHDLC "+word, "")
			terminal("RAWHDLC", "RAWHDLC "+word)
			if tc.initialHP == "N" {
				terminal("HPOLL ON", "")
			}
			terminal("HPOLL", "HPOLL ON")
			terminal("XMITOK", "XMITOK OFF")
			exchange(t, peer, "HOST "+tc.wantHO+"\r", "")
			exchange(t, peer, "\x01\x01OGG\x17", "\x01OGG\x00\x17")
			for _, step := range []struct{ q, r string }{{"HO", tc.wantHO}, {"RW", tc.wantRW}, {"HP", "Y"}, {"KI", "$00"}, {"XO", "N"}, {"OP", "PA"}} {
				command(step.q, step.r)
			}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestProfileStopsOnUnsafeInput(t *testing.T) {
	for _, tc := range []struct{ name, reply string }{{"transmit enabled", "\x01OXOY\x17"}, {"unrelated block", "\x01?queued\x17"}} {
		t.Run(tc.name, func(t *testing.T) {
			host, peer := net.Pipe()
			defer host.Close()
			defer peer.Close()
			result := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				result <- SwitchProfile(ctx, host, "native-ax25")
			}()
			exchange(t, peer, "\x01OXO\x17", tc.reply)
			if err := <-result; err == nil {
				t.Fatal("unsafe input accepted")
			}
		})
	}
}
func TestProfileStopsWithOutstandingData(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result <- SwitchProfile(ctx, host, "rawhdlc")
	}()
	for _, v := range []string{"XON", "KI$00", "OPPA", "HO$03", "RWN", "HPY"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	exchange(t, peer, "\x01@CO\x17", "\x01@CO00200\x17")
	if err := <-result; err == nil {
		t.Fatal("outstanding data accepted")
	}
}
func TestAllDisconnectedRequiresEveryChannel(t *testing.T) {
	if allDisconnected("CH. 0 - DISCONNECTED CH. 0 - DISCONNECTED") {
		t.Fatal("duplicate accepted")
	}
}

func TestAlreadyMatchingProfileDoesNotChangeSettings(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result <- SwitchProfile(ctx, host, "rawhdlc")
	}()
	for _, v := range []string{"XON", "KI$00", "OPPA", "HO$01", "RWY", "HPY"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
func TestEntryQuietRejectsTerminalPrompt(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	go func() { peer.Write([]byte("\r\ncmd:")) }()
	d := diagnostic{port: host, reader: bufio.NewReader(host)}
	if err := profileEntryQuiet(context.Background(), &d); err == nil {
		t.Fatal("terminal prompt accepted")
	}
}

func TestTransitionPromptIgnoresBinaryBlocks(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	result := make(chan error, 1)
	go func() {
		d := diagnostic{port: host, reader: bufio.NewReader(host)}
		result <- profileTransitionPrompt(context.Background(), &d)
	}()
	if _, err := peer.Write([]byte("\x01?\r\ncmd:\x10\x17binary\x17")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		t.Fatalf("accepted prompt inside frame: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if _, err := peer.Write([]byte("\r\ncmd:")); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
func TestResumeFromTerminal(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(8 * time.Second))
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		result <- ResumeProfileFromTerminal(ctx, host, "native-ax25")
	}()
	exchange(t, peer, "\x18", "\x01?\x00\x17\r\ncmd:")
	terminal := func(req, reply string) { exchange(t, peer, req+"\r", reply+"\r\ncmd:") }
	for _, x := range []struct{ q, r string }{{"HOST", "HOST $00"}, {"XMITOK", "XMITOK OFF"}, {"KISS", "KISS $00"}, {"OPMODE", "OPMODE PACKET"}, {"EXPERT", "EXPERT ON"}, {"RAWHDLC", "RAWHDLC ON"}, {"HPOLL", "HPOLL ON"}} {
		terminal(x.q, x.r)
	}
	var status []string
	for i := 0; i < 10; i++ {
		status = append(status, fmt.Sprintf("Ch. %d - DISCONNECTED", i))
	}
	terminal("CSTATUS", strings.Join(status, "\r\n"))
	terminal("RAWHDLC OFF", "")
	terminal("RAWHDLC", "RAWHDLC OFF")
	terminal("HPOLL", "HPOLL ON")
	terminal("XMITOK", "XMITOK OFF")
	exchange(t, peer, "HOST $03\r", "")
	exchange(t, peer, "\x01\x01OGG\x17", "\x01OGG\x00\x17")
	for _, v := range []string{"HO$03", "RWN", "HPY", "KI$00", "XON", "OPPA"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
func TestResumeRejectsEnabledTransmit(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result <- ResumeProfileFromTerminal(ctx, host, "native-ax25")
	}()
	exchange(t, peer, "\x18", "\r\ncmd:")
	exchange(t, peer, "HOST\r", "HOST $00\r\ncmd:")
	exchange(t, peer, "XMITOK\r", "XMITOK ON\r\ncmd:")
	if err := <-result; err == nil {
		t.Fatal("accepted XMITOK ON")
	}
}

func TestTerminalRXRequiresVerifiedInhibit(t *testing.T) {
	for _, initial := range []string{"XMITOK ON", "UNKNOWN"} {
		t.Run(initial, func(t *testing.T) {
			host, peer := net.Pipe()
			defer peer.Close()
			defer host.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- PrepareNativeRX(ctx, host, func(s string) { t.Log(s) }) }()
			exchange(t, peer, "HOST\r", "HOST $00\r\ncmd:")
			exchange(t, peer, "XMITOK\r", initial+"\r\ncmd:")
			if initial == "XMITOK ON" {
				exchange(t, peer, "XMITOK OFF\r", "\r\ncmd:")
				exchange(t, peer, "XMITOK\r", "XMITOK ON\r\ncmd:")
			}
			if err := <-done; err == nil || !strings.Contains(err.Error(), "XMITOK") || ctx.Err() != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStandaloneToNativeRX(t *testing.T) {
	testNativeRX(t, false)
}

func TestRawToNativeRX(t *testing.T) {
	testNativeRX(t, true)
}

func TestRawRXRejectsUnsafeState(t *testing.T) {
	for _, steps := range [][][2]string{
		{{"XO", "?"}},
		{{"XO", "Y"}, {"XON", "\x00"}, {"XO", "Y"}},
		{{"XO", "N"}, {"XO", "N"}, {"KI", "$00"}, {"OP", "PA"}, {"HO", "$03"}},
	} {
		host, peer := net.Pipe()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		done := make(chan error, 1)
		go func() { done <- PrepareRawToNativeRX(ctx, host, func(string) {}) }()
		for _, step := range steps {
			exchange(t, peer, "\x01O"+step[0]+"\x17", "\x01O"+step[0][:2]+step[1]+"\x17")
		}
		err := <-done
		host.Close()
		peer.Close()
		cancel()
		if err == nil || !strings.Contains(err.Error(), "unerwartete Antwort") {
			t.Fatalf("unsafe state: %v", err)
		}
	}
}

func testNativeRX(t *testing.T, raw bool) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	peer.SetDeadline(time.Now().Add(6 * time.Second))
	done := make(chan error, 1)
	prepare := PrepareNativeRX
	if raw {
		prepare = PrepareRawToNativeRX
	}
	go func() { done <- prepare(ctx, host, func(s string) { t.Log(s) }) }()
	if raw {
		for _, step := range [][2]string{{"XO", "Y"}, {"XON", "\x00"}, {"XO", "N"}, {"KI", "$00"}, {"OP", "PA"}, {"HO", "$01"}, {"RW", "Y"}, {"HP", "Y"}, {"HB", "1200"}} {
			exchange(t, peer, "\x01O"+step[0]+"\x17", "\x01O"+step[0][:2]+step[1]+"\x17")
		}
		exchange(t, peer, "\x01OHON\x17", "\r\ncmd:")
	}
	var status []string
	for i := range 10 {
		status = append(status, fmt.Sprintf("Ch. %d - IO DISCONNECTED", i))
	}
	exchange(t, peer, "HOST\r", "HOST $00\r\ncmd:")
	if raw {
		exchange(t, peer, "XMITOK\r", "XMITOK OFF\r\ncmd:")
	} else {
		exchange(t, peer, "XMITOK\r", "XMITOK ON\r\ncmd:")
		exchange(t, peer, "XMITOK OFF\r", "\r\ncmd:")
	}
	for _, s := range [][2]string{
		{"XMITOK", "XMITOK OFF"},
		{"OPMODE", "OPMODE PACKET"},
		{"BEACON", "BEACON EVERY 90 (900 SEC.)"}, {"BEACON EVERY 0", ""}, {"BEACON", "BEACON EVERY 0 (00 SEC.)"},
		{"HID", "HID ON"}, {"HID OFF", ""}, {"HID", "HID OFF"},
		{"RELINK", "RELINK ON"}, {"RELINK OFF", ""}, {"RELINK", "RELINK OFF"},
		{"CFROM", "CFROM ALL"}, {"CFROM NONE", ""}, {"CFROM", "CFROM NONE"}, {"DFROM", "DFROM NONE"},
		{"HOST", "HOST $00"}, {"XMITOK", "XMITOK OFF"}, {"KISS", "KISS $00"}, {"OPMODE", "OPMODE PACKET"},
		{"EXPERT", "EXPERT ON"},
	} {
		exchange(t, peer, s[0]+"\r", s[1]+"\r\ncmd:")
	}
	if raw {
		exchange(t, peer, "RAWHDLC\r", "RAWHDLC ON\r\ncmd:")
	} else {
		exchange(t, peer, "RAWHDLC\r", "RAWHDLC OFF\r\ncmd:")
	}
	exchange(t, peer, "HPOLL\r", "HPOLL ON\r\ncmd:")
	exchange(t, peer, "CSTATUS\r", strings.Join(status, "\r\n")+"\r\ncmd:")
	if raw {
		exchange(t, peer, "RAWHDLC OFF\r", "\r\ncmd:")
	}
	for _, s := range [][2]string{
		{"RAWHDLC", "RAWHDLC OFF"}, {"HPOLL", "HPOLL ON"}, {"XMITOK", "XMITOK OFF"},
	} {
		exchange(t, peer, s[0]+"\r", s[1]+"\r\ncmd:")
	}
	exchange(t, peer, "HOST $03\r", "")
	exchange(t, peer, "\x01\x01OGG\x17", "\x01OGG\x00\x17")
	for _, v := range []string{"HO$03", "RWN", "HPY", "KI$00", "XON", "OPPA"} {
		exchange(t, peer, "\x01O"+v[:2]+"\x17", "\x01O"+v+"\x17")
	}
	for i := range 10 {
		ctl := string(rune(0x40 + i))
		exchange(t, peer, "\x01"+ctl+"CO\x17", "\x01"+ctl+"CO00000\x17")
	}
	if raw {
		exchange(t, peer, "\x01OHB\x17", "\x01OHB1200\x17")
		exchange(t, peer, "\x01OXO\x17", "\x01OXON\x17")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRXStopsOnUnverifiedRelink(t *testing.T) {
	host, peer := net.Pipe()
	defer host.Close()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- terminalRXSetting(ctx, &diagnostic{port: host, reader: bufio.NewReader(host)}, "RELINK", "OFF")
	}()
	exchange(t, peer, "RELINK\r", "RELINK ON\r\ncmd:")
	exchange(t, peer, "RELINK OFF\r", "\r\ncmd:")
	exchange(t, peer, "RELINK\r", "RELINK ON\r\ncmd:")
	if err := <-done; err == nil || !strings.Contains(err.Error(), "nicht bestätigt") {
		t.Fatal(err)
	}
}
