package main

import (
	"radiodeck/internal/ax25"
	"strings"
	"testing"
)

func TestDecodeFrame(t *testing.T) {
	src, _ := ax25.ParseAddress("N0CALL")
	dst, _ := ax25.ParseAddress("APRS")
	via, _ := ax25.ParseAddress("WIDE1-1")
	f, err := ax25.NewUIFrame(src, dst, []ax25.Address{via}, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	kind, text := decodeFrame(raw)
	if kind != "ui" || !strings.Contains(text, "N0CALL>APRS,WIDE1-1 [UI PID F0] hello") {
		t.Fatal(kind, text)
	}
	kind, _ = decodeFrame([]byte{1, 2})
	if kind != "invalid" {
		t.Fatal(kind)
	}
}

func TestControlNames(t *testing.T) {
	from, _ := ax25.ParseAddress("TEST-7")
	to, _ := ax25.ParseAddress("TEST")
	header, err := ax25.EncodeAddressBlock(from, to, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	for ctl, name := range map[byte]string{0x3f: "SABM", 0x6f: "SABME", 0x73: "UA", 0x20: "I", 0x31: "RR", 0x53: "DISC", 0x1f: "DM"} {
		kind, text := decodeFrame(append(header, ctl))
		if kind != "control" || !strings.Contains(text, "["+name+" CTL ") {
			t.Fatal(text)
		}
	}
}
