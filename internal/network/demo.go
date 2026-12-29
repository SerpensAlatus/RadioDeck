package network

import (
	"context"
	"time"
)

// Demo directory and links exist only in memory. No credentials, disk or dialer.
func NewDemo() *Manager {
	return newManager("", []Node{
		{Call: "DB0SIM-1", Kind: "radio", Port: 1},
		{Call: "DB0NET-3", Kind: "axudp", Port: 2, Host: "node.example.org", UDP: 10093},
		{Call: "DL0SIM-7", Kind: "netrom"},
	}, demoEngine{}, true)
}

type demoEngine struct{}

func (demoEngine) Tables(context.Context) (Tables, error) {
	return Tables{
		Local:  "SIM",
		Ports:  []string{"1 Packet · 1200 Bd", "2 AXUDP"},
		Nodes:  []string{"SIM:DB0SIM-1  NET:DB0NET-3  LAB:DL0SIM-7"},
		Routes: []string{"1 DB0SIM-1  200  1", "2 DB0NET-3  180  2"},
	}, nil
}

func (demoEngine) Run(ctx context.Context, _ Node, up func()) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(650 * time.Millisecond):
		up()
	}
	<-ctx.Done()
	return ctx.Err()
}
