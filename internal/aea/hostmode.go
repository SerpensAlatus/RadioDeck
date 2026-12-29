// Package aea implements the AEA PK-232 Host Mode wire format.
// RAWHDLC payloads carry AX.25 bytes without HDLC flags or FCS.
package aea

import "errors"

const (
	soh = 0x01
	dle = 0x10
	etb = 0x17

	// PK-232MBX Operating Manual A-47, HOST bits 0 and 1.
	HostSeparateMailDrop = "$03"
	ControlMailDropTX    = 0x60
	ControlMailDropRX    = 0x70
	ControlEcho          = 0x2f
	// Technical Reference §§4.2–4.4, 4.6 and 4.8.
	ControlMonitor      = 0x3f
	ControlRawTX        = 0x20
	ControlRawRX        = ControlMonitor
	ControlCommand      = 0x4f // Global command (host) or command response (TNC).
	ControlStatus       = 0x5f
	MaxHostPayload      = 330
	MaxPacketTNCPayload = 392
)

var (
	ErrInvalidControl = errors.New("aea: reserved byte in control position")
	ErrInvalidEscape  = errors.New("aea: invalid payload escape")
	ErrPayloadTooLong = errors.New("aea: payload exceeds block limit")
	ErrTruncatedBlock = errors.New("aea: incomplete host mode block")
)

// Block is an unescaped Host Mode block. Control interpretation depends on
// direction and the current TNC mode.
type Block struct {
	Control byte
	Payload []byte
}

func reserved(b byte) bool {
	return b == soh || b == dle || b == etb
}

// EncodeHostBlock encodes a host-to-TNC block. The caller selects the
// direction-specific control value and supplies the complete payload.
func EncodeHostBlock(block Block) ([]byte, error) {
	if reserved(block.Control) {
		return nil, ErrInvalidControl
	}
	if len(block.Payload) > MaxHostPayload {
		return nil, ErrPayloadTooLong
	}
	wire := make([]byte, 0, 3+len(block.Payload))
	wire = append(wire, soh, block.Control)
	for _, b := range block.Payload {
		if reserved(b) {
			wire = append(wire, dle)
		}
		wire = append(wire, b)
	}
	return append(wire, etb), nil
}

type decoderState uint8

const (
	seekingHeader decoderState = iota
	readingControl
	readingPayload
	discardingBlock
)

// Decoder consumes packet-mode Host Mode traffic from the TNC. Its zero
// value is ready to use. A single reader owns each Decoder.
type Decoder struct {
	state   decoderState
	control byte
	escaped bool
	payload []byte
}

// Push consumes one byte. It returns a block at ETB, or an error when it
// detects malformed input. Otherwise both results are nil. Returned
// payloads belong to the caller and survive subsequent calls.
func (d *Decoder) Push(b byte) (*Block, error) {
	if d.escaped {
		d.escaped = false
		if d.state == discardingBlock {
			return nil, nil
		}
		if !reserved(b) {
			d.state = discardingBlock
			return nil, ErrInvalidEscape
		}
		return nil, d.appendPayload(b)
	}

	if b == soh {
		interrupted := d.state == readingPayload
		d.state = readingControl
		d.payload = d.payload[:0]
		if interrupted {
			return nil, ErrTruncatedBlock
		}
		return nil, nil
	}

	switch d.state {
	case readingControl:
		if reserved(b) {
			d.state = seekingHeader
			return nil, ErrInvalidControl
		}
		d.control = b
		d.state = readingPayload
	case readingPayload:
		switch b {
		case dle:
			d.escaped = true
		case etb:
			block := &Block{Control: d.control, Payload: d.payload}
			*d = Decoder{}
			return block, nil
		default:
			return nil, d.appendPayload(b)
		}
	case discardingBlock:
		switch b {
		case dle:
			d.escaped = true
		case etb:
			d.state = seekingHeader
		}
	}
	return nil, nil
}

func (d *Decoder) appendPayload(b byte) error {
	if len(d.payload) == MaxPacketTNCPayload {
		d.state = discardingBlock
		return ErrPayloadTooLong
	}
	d.payload = append(d.payload, b)
	return nil
}

// Finish reports a partial block at the end of a stream and resets the
// decoder. A previously reported malformed block produces no second error.
func (d *Decoder) Finish() error {
	state := d.state
	*d = Decoder{}
	if state == readingControl || state == readingPayload {
		return ErrTruncatedBlock
	}
	return nil
}
