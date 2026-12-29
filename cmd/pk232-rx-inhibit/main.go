// pk232-rx-inhibit is an operator-invoked, receive-only preparation tool.
package main

import (
	"context"
	"flag"
	"log"
	"radiodeck/internal/aea"
	"radiodeck/internal/aeaserial"
	"time"
)

func main() {
	device := flag.String("device", "", "exclusive PK-232 serial device in confirmed HOST $01")
	flag.Parse()
	if *device == "" {
		log.Fatal("-device is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	port, err := aeaserial.OpenWithLineMode(ctx, *device, 9600, true)
	if err != nil {
		log.Fatal(err)
	}
	defer port.Close()
	p, ok := port.(aea.DiagnosticPort)
	if !ok {
		log.Fatal("serial port lacks read deadlines")
	}
	if err := aea.InhibitTransmit(ctx, p); err != nil {
		log.Fatal(err)
	}
	log.Print("XMITOK OFF verified; no RF transmission requested")
}
