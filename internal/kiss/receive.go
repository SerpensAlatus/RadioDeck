// Package kiss reads KISS data frames from a byte stream. It has no TX path.
package kiss

import (
	"bufio"
	"io"
)

const (
	fend = 0xc0
	fesc = 0xdb
)

// Receive ignores noise before the first delimiter and non-data commands.
// The payload is valid only until the callback returns.
func Receive(r io.Reader, frame func(port byte, payload []byte)) error {
	in := bufio.NewReader(r)
	var data [4096]byte // including the port/command octet
	var n int
	var active, escaped bool
	for {
		b, err := in.ReadByte()
		if err != nil {
			return err
		}
		if b == fend {
			if active && !escaped && n > 0 && data[0]&15 == 0 {
				frame(data[0]>>4, data[1:n])
			}
			n, active, escaped = 0, true, false
			continue
		}
		if !active || n == len(data) {
			active = false // discard through next delimiter
			continue
		}
		if escaped {
			escaped = false
			switch b {
			case 0xdc:
				b = fend
			case 0xdd:
				b = fesc
			default:
				active = false
				continue
			}
		} else if b == fesc {
			escaped = true
			continue
		}
		data[n] = b
		n++
	}
}
