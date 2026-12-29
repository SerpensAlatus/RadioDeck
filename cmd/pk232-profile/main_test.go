package main

import (
	"bytes"
	"testing"
)

func TestTraceTailIsBounded(t *testing.T) {
	b := tail(nil, bytes.Repeat([]byte{1}, 1100))
	if len(b) != 1024 {
		t.Fatal(len(b))
	}
	b = tail(b, []byte{2, 3})
	if len(b) != 1024 || b[1022] != 2 || b[1023] != 3 {
		t.Fatal("wrong tail")
	}
}
