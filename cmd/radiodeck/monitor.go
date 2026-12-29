package main

import (
	"fmt"
	"radiodeck/internal/ax25"
	"strings"
)

// decodeFrame labels connected frames without assuming a negotiated modulus.
func decodeFrame(raw []byte) (string, string) {
	f, err := ax25.Decode(raw)
	if err != nil {
		return "invalid", fmt.Sprintf("Ungültiger AX.25-Rahmen: % X", raw)
	}
	path := ""
	for _, p := range f.Path {
		path += "," + p.String()
	}
	header := f.Source.String() + ">" + f.Dest.String() + path
	if f.IsUI() {
		return "ui", fmt.Sprintf("%s [UI PID %02X] %s", header, f.PID, strings.ToValidUTF8(string(f.Info), "�"))
	}
	return "control", fmt.Sprintf("%s [%s CTL %02X]", header, ax25.ControlName(f.Control), f.Control)
}
