package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// Independent wire examples. The address block swaps command and response
// bits, and the control byte includes the poll/final bit where applicable.
func frames() []string {
	const ab = "9C6086829898EE9C608682989861" // N0CALL -> N0CALL-7
	return []string{
		ab + "3F",
		"9C6086829898609C6086829898EF73",
		ab + "00F048490D",
		"9C6086829898609C6086829898EF21",
		"9C6086829898E09C60868298986F20F04F4B0D",
		"9C60868298986E9C6086829898E121",
		ab + "53",
		"9C6086829898609C6086829898EF73",
	}
}

func TestCapture(t *testing.T) {
	for _, format := range []string{"%s", "12:00 | RX | AFSK | ch=1 | data | HEX=%s", "100,1,TncFrag4,1,1,Simplex,%s,2,1,-1,"} {
		var in, out bytes.Buffer
		for _, f := range frames() {
			fmt.Fprintf(&in, format+"\r\n", f)
		}
		if err := check(&in, &out); err != nil {
			t.Fatal(err, out.String())
		}
		for _, want := range []string{"N0CALL > N0CALL-7  SABM", "N(S)=0 PID=F0", "N(R)=1", "OK ·"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal(out.String())
			}
		}
	}
}

func TestRejectCapture(t *testing.T) {
	for _, tc := range []struct {
		name    string
		row     int
		control string
	}{
		{"SABME", 0, "7F"}, {"UA without F", 1, "63"}, {"wrong NS", 2, "02F04849"},
		{"unknown PID", 2, "00CF4849"}, {"unseen NR", 3, "41"}, {"UA instead of DISC", 6, "73"},
		{"missing UA", 7, ""}, {"truncated", 4, "20"}, {"unacknowledged reply", 5, "01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := frames()
			f[tc.row] = f[tc.row][:28] + tc.control
			if tc.control == "" {
				f = f[:tc.row]
			}
			if err := check(strings.NewReader(strings.Join(f, "\n")), io.Discard); err == nil {
				t.Fatal("accepted invalid trace")
			}
		})
	}
	if _, err := packet("100,1,TncFrag4,1,1,CH1,01,4,1,-1,"); err == nil {
		t.Error("wrong modem")
	}
	if _, err := packet("100,1,TncFrag5,1,1,CH1,01,2,1,-1,"); err == nil {
		t.Error("unknown CSV layout")
	}
}

func TestCaptureModuloWrap(t *testing.T) {
	f := frames()
	var in bytes.Buffer
	fmt.Fprintln(&in, f[0])
	fmt.Fprintln(&in, f[1])
	// Nine messages, each acknowledged, then a reply acknowledging N(R)=1.
	for i := 0; i < 9; i++ {
		fmt.Fprintf(&in, "%s%02XF048490D\n", f[2][:28], (i%8)<<1)
		fmt.Fprintf(&in, "%s%02X\n", f[3][:28], ((i+1)%8)<<5|1)
	}
	fmt.Fprintln(&in, strings.Join(f[4:], "\n"))
	if err := check(&in, io.Discard); err != nil {
		t.Fatal(err)
	}
}
