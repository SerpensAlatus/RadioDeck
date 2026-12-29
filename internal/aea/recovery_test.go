package aea

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGGDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, input, detail string }{
		{"silent", "", "rx_bytes=0"},
		{"noise", "noise", "outside=5"},
		{"partial", "\x01pprivate", "partial=true"},
		{"unmatched", "\x01OOPPA\x17", "last_ctl=4f"},
		{"terminal", "\r\ncmd:", "terminal=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, p := net.Pipe()
			defer p.Close()
			p.SetDeadline(time.Now().Add(3 * time.Second))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := NewSession(SessionConfig{Profile: AX25MBX, SingleConnection: tc.name != "terminal", CommandTimeout: 100 * time.Millisecond,
				Open: func(context.Context) (Port, error) { return host, nil }})
			done := make(chan error, 1)
			go func() { done <- s.Run(ctx) }()
			exchange(t, p, "\x01\x01OGG\x17", tc.input)
			err := await(t, done)
			if (tc.name != "terminal" && !errors.Is(err, context.DeadlineExceeded)) || !strings.Contains(err.Error(), tc.detail) || strings.Contains(err.Error(), "private") || s.State() != Stopped {
				t.Fatalf("timeout: %v", err)
			}
			if errors.Is(err, ErrTerminal) != (tc.name == "terminal") {
				t.Fatal(err)
			}
		})
	}
}

func TestMBXRecoveryStates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ports := make(chan Port, 2)
	peer := func() net.Conn {
		h, p := net.Pipe()
		t.Cleanup(func() { p.Close() })
		p.SetDeadline(time.Now().Add(4 * time.Second))
		ports <- h
		return p
	}
	first, second := peer(), peer()
	states := []State{}
	mail := make(chan []byte, 1)
	s := NewSession(SessionConfig{Profile: AX25MBX, RetryMin: time.Millisecond, PollInterval: 10 * time.Millisecond, CommandTimeout: 150 * time.Millisecond,
		Open: func(ctx context.Context) (Port, error) {
			select {
			case p := <-ports:
				return p, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		OnState:    func(state State) { states = append(states, state) },
		OnMailDrop: func(b []byte) { mail <- b }})
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	mbxHandshake(t, first, "$03", "Y")
	exchange(t, first, "\x01OGG\x17", "")
	if err := s.QueueMailDrop(LoginMailDrop); err != nil {
		t.Fatal(err)
	}
	mbxHandshake(t, second, "$03", "Y")
	exchange(t, second, "\x01OGG\x17", "\x01presumed\x17")
	if string(await(t, mail)) != "resumed" {
		t.Fatal("missing mail")
	}
	cancel()
	if !errors.Is(await(t, done), context.Canceled) {
		t.Fatal("unexpected exit")
	}
	if !slices.Equal(states, []State{Opening, Resync, Verifying, Polling, Recovering, Opening, Resync, Verifying, Polling, Stopped}) {
		t.Fatal(states)
	}
}
