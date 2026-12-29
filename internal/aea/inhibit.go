package aea

import (
	"bufio"
	"context"
	"fmt"
)

// InhibitTransmit sends only XMITOK OFF and its readback in an already
// confirmed Host Mode session. It does not poll, enter modes, or retry.
func InhibitTransmit(ctx context.Context, port DiagnosticPort) error {
	d := diagnostic{port: port, reader: bufio.NewReader(port)}
	ack, err := d.command(ctx, "XON")
	if err != nil {
		return fmt.Errorf("XMITOK OFF delivery or acknowledgement uncertain: %w", err)
	}
	if len(ack) != 1 || ack[0] != 0 {
		return fmt.Errorf("XMITOK OFF rejected or unexpected acknowledgement: %x", ack)
	}
	value, err := d.command(ctx, "XO")
	if err != nil {
		return fmt.Errorf("XMITOK readback uncertain: %w", err)
	}
	if string(value) != "N" {
		return fmt.Errorf("XMITOK readback is %x, expected N", value)
	}
	return nil
}
