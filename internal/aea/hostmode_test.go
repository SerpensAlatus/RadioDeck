package aea

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

func TestHostWireVectors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block Block
		wire  []byte
	}{
		{"manual section 4.1.5", Block{ControlRawTX, []byte{4, 1, 5, 16, 18}}, []byte{1, 0x20, 4, 16, 1, 5, 16, 16, 18, 23}},
		{"raw data with escaped ETB", Block{ControlRawRX, []byte{23, 0xff}}, []byte{1, 0x3f, 16, 23, 0xff, 23}},
		{"poll", Block{ControlCommand, []byte("GG")}, []byte{1, 0x4f, 'G', 'G', 23}},
		{"idle poll response", Block{ControlCommand, []byte{'G', 'G', 0}}, []byte{1, 0x4f, 'G', 'G', 0, 23}},
		{"raw HDLC switch", Block{ControlCommand, []byte("RWY")}, []byte{1, 0x4f, 'R', 'W', 'Y', 23}},
		{"empty block", Block{ControlStatus, nil}, []byte{1, 0x5f, 23}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := EncodeHostBlock(tc.block)
			if err != nil || !bytes.Equal(wire, tc.wire) {
				t.Fatalf("encode = %x, %v; want %x", wire, err, tc.wire)
			}
			var d Decoder
			for i, b := range wire {
				block, err := d.Push(b)
				if err != nil {
					t.Fatal(err)
				}
				if i == len(wire)-1 {
					if !reflect.DeepEqual(block, &tc.block) {
						t.Fatalf("decode = %#v; want %#v", block, tc.block)
					}
				} else if block != nil {
					t.Fatalf("premature block at byte %d", i)
				}
			}
		})
	}
}

func TestHostPayloadLimit(t *testing.T) {
	payload := bytes.Repeat([]byte{etb}, 331)
	wire, err := EncodeHostBlock(Block{ControlRawTX, payload[:330]})
	if err != nil || len(wire) != 663 {
		t.Fatalf("maximum stuffed block: len=%d, err=%v", len(wire), err)
	}
	if _, err := EncodeHostBlock(Block{ControlRawTX, payload}); !errors.Is(err, ErrPayloadTooLong) {
		t.Fatalf("oversized block error = %v", err)
	}
	for _, ctl := range []byte{1, 16, 23} {
		if _, err := EncodeHostBlock(Block{Control: ctl}); !errors.Is(err, ErrInvalidControl) {
			t.Fatalf("invalid control %x error = %v", ctl, err)
		}
	}
}

func TestDecoderRecovery(t *testing.T) {
	valid := []byte{1, 0x3f, 0x42, 23}
	for _, tc := range []struct {
		name   string
		prefix []byte
		want   error
	}{
		{"noise and repeated SOH", []byte{23, 16, 0xff, 1}, nil},
		{"unexpected SOH", []byte{1, 0x3f, 0x99}, ErrTruncatedBlock},
		{"invalid control", []byte{1, 23}, ErrInvalidControl},
		{"invalid escape", []byte{1, 0x3f, 16, 0xff, 16, 1, 0x3f, 23}, ErrInvalidEscape},
		{"oversized block", append([]byte{1, 0x3f}, bytes.Repeat([]byte{0x42}, 393)...), ErrPayloadTooLong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d Decoder
			var got error
			var blocks []*Block
			for _, b := range append(append(tc.prefix, valid...), valid...) {
				block, err := d.Push(b)
				if block != nil {
					blocks = append(blocks, block)
				}
				if err != nil {
					if got != nil {
						t.Fatalf("unexpected second error: %v", err)
					}
					got = err
				}
			}
			if !errors.Is(got, tc.want) || len(blocks) != 2 ||
				!reflect.DeepEqual(blocks[0], &Block{ControlRawRX, []byte{0x42}}) ||
				!reflect.DeepEqual(blocks[1], blocks[0]) {
				t.Fatalf("recovery produced %d blocks and error %v; want two blocks and %v", len(blocks), got, tc.want)
			}
			blocks[1].Payload[0] = 0
			if blocks[0].Payload[0] != 0x42 {
				t.Fatal("decoded blocks share storage")
			}
		})
	}
}

func TestDecoderLimitAndFinish(t *testing.T) {
	var d Decoder
	wire := append([]byte{1, 0x3f}, bytes.Repeat([]byte{16, 16}, 392)...)
	for _, b := range wire {
		block, err := d.Push(b)
		if block != nil || err != nil {
			t.Fatalf("before ETB: block=%v, error=%v", block, err)
		}
	}
	block, err := d.Push(23)
	if err != nil || block == nil || !bytes.Equal(block.Payload, bytes.Repeat([]byte{16}, 392)) {
		t.Fatalf("maximum block: block=%v, error=%v", block, err)
	}
	for _, partial := range [][]byte{{1}, {1, 0x3f}, {1, 0x3f, 16}} {
		for _, b := range partial {
			d.Push(b)
		}
		if err := d.Finish(); !errors.Is(err, ErrTruncatedBlock) {
			t.Fatalf("Finish after %x = %v", partial, err)
		}
		if err := d.Finish(); err != nil {
			t.Fatalf("Finish after reset = %v", err)
		}
	}
}
