package kiss

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReceive(t *testing.T) {
	wire := "noise\xc0\xc0\x51ignored\xc0\x50A\xdb\xdc\xdb\xddB\xc0" +
		"\x00bad\xdb\x01\xc0\x00bad\xdb\xc0" +
		"\x00" + strings.Repeat("x", 4096) + "\xc0" +
		"\xdb\xdcok\xc0\x00incomplete"
	var packets []string
	err := Receive(iotest.OneByteReader(strings.NewReader(wire)), func(port byte, raw []byte) {
		packets = append(packets, string(port)+string(raw))
	})
	if err != io.EOF || !slices.Equal(packets, []string{"\x05A\xc0\xdbB", "\x0cok"}) {
		t.Fatalf("packets %q, err %v", packets, err)
	}
}

func TestMaximumFrame(t *testing.T) {
	payload := bytes.Repeat([]byte{1}, 4095)
	wire := append([]byte{fend, 0}, payload...)
	var got []byte
	Receive(bytes.NewReader(append(wire, fend)), func(_ byte, raw []byte) { got = bytes.Clone(raw) })
	if !bytes.Equal(got, payload) {
		t.Fatal("maximum frame rejected")
	}
}
