// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

package aea

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for simulated session")
		var zero T
		return zero
	}
}

type shortPort struct{ net.Conn }

type emptyReader struct{ calls atomic.Int32 }

func TestDiagnosticsExcludePacketData(t *testing.T) {
	s := NewSession(SessionConfig{})
	s.recordReply(&Block{Control: ControlCommand, Payload: []byte("GG\x00")})
	s.recordReply(&Block{Control: ControlRawRX, Payload: []byte("private")})
	s.report(errors.New("serial failure"))
	count, reply, at := s.Diagnostics()
	if count != 1 || reply != "4F 474700" || at.IsZero() {
		t.Fatalf("diagnostics = %d, %q, %v", count, reply, at)
	}
}

func (r *emptyReader) Read([]byte) (int, error) {
	r.calls.Add(1)
	return 0, nil
}

func TestReaderStopsOnRepeatedEmptyReads(t *testing.T) {
	r := new(emptyReader)
	events := make(chan readEvent, 1)
	var peak atomic.Int32
	var full atomic.Uint64
	start := time.Now()
	readBlocks(context.Background(), r, events, &peak, &full, new(wireTrace))
	e := await(t, events)
	if !e.fatal || !errors.Is(e.err, io.ErrNoProgress) || r.calls.Load() != 10 {
		t.Fatalf("event = %+v, reads = %d", e, r.calls.Load())
	}
	if time.Since(start) < 70*time.Millisecond {
		t.Fatal("empty reads were retried without pacing")
	}
}

func (p shortPort) Write(data []byte) (int, error) {
	return p.Conn.Write(data[:min(2, len(data))])
}

type simulation struct {
	ports    chan Port
	ready    chan Firmware
	rx       chan []byte
	fail     chan error
	accepted chan struct{}
	*Session
}

func runSimulation(t *testing.T, interval time.Duration) *simulation {
	t.Helper()
	sim := &simulation{
		ports: make(chan Port, 2), ready: make(chan Firmware, 4),
		rx: make(chan []byte, 4), fail: make(chan error, 8), accepted: make(chan struct{}, 4),
	}
	sim.Session = NewSession(SessionConfig{
		Open: func(ctx context.Context) (Port, error) {
			select {
			case port := <-sim.ports:
				return port, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		OnReady:      func(f Firmware) { sim.ready <- f },
		OnFrame:      func(p []byte) { sim.rx <- p },
		OnTXAccepted: func() { sim.accepted <- struct{}{} },
		OnError:      func(err error) { sim.fail <- err },
		PollInterval: interval, HealthInterval: interval,
		CommandTimeout: 250 * time.Millisecond, TransmitTimeout: 350 * time.Millisecond, RetryMin: time.Millisecond,
	})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sim.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := await(t, done); !errors.Is(err, context.Canceled) {
			t.Errorf("Run returned %v", err)
		}
	})
	return sim
}

func (s *simulation) attach(t *testing.T) net.Conn {
	t.Helper()
	host, tnc := net.Pipe()
	t.Cleanup(func() { tnc.Close() })
	tnc.SetDeadline(time.Now().Add(4 * time.Second))
	s.ports <- shortPort{host}
	return tnc
}

func exchange(t *testing.T, tnc net.Conn, want, response string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(tnc, got); err != nil || string(got) != want {
		t.Fatalf("serial request = %x, %v; want %x", got, err, want)
	}
	if response != "" {
		if _, err := io.WriteString(tnc, response); err != nil {
			t.Fatal(err)
		}
	}
}

func initializeSimulated(t *testing.T, tnc net.Conn, poll byte) {
	t.Helper()
	initializeSimulatedDevice(t, tnc, poll, false)
}

func initializeSimulatedDevice(t *testing.T, tnc net.Conn, poll byte, requirePTT bool) {
	t.Helper()
	type step struct{ request, response string }
	steps := []step{
		{"\x01\x01OGG\x17", "\x01?queued\x17"},
		{"\x01OOP\x17", "\x01ORWY\x17\x01OOPPA\x17"},
		{"\x01ORW\x17", "\x01ORWY\x17"},
		{"\x01OKI\x17", "\x01OKI$00\x17"},
		{"\x01OCE\x17", "\x01OCET\x17"},
		{"\x01OTR\x17", "\x01OTRN\x17"},
		{"\x01OHI\x17", "\x01OHIN\x17"},
		{"\x01OBE\x17", "\x01OBEE 0\x17"},
	}
	if requirePTT {
		steps = append(steps, step{"\x01OXO\x17", "\x01OXON\x17"})
	}
	steps = append(steps, []step{
		{"\x01OHP\x17", "\x01OHP" + string(poll) + "\x17"},
		{"\x01OAE$0006\x17", "\x01OAE\x00\x17"},
		{"\x01OMM\x17", "\x01OMM$86\x17"},
		{"\x01OMM\x17", "\x01OMM$07\x17"},
		{"\x01OMM\x17", "\x01OMM$29\x17"},
	}...)
	for _, step := range steps {
		exchange(t, tnc, step.request, step.response)
	}
}

func TestSessionUnsolicitedRXAndTX(t *testing.T) {
	sim := runSimulation(t, time.Hour)
	if err := sim.Enqueue([]byte{1}); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	tnc := sim.attach(t)
	initializeSimulated(t, tnc, 'N')
	if f := await(t, sim.ready); f.String() != "86-07-29" {
		t.Fatal(f)
	}
	if _, err := io.WriteString(tnc, "\x01?\x10x\x17\x01?\x10\x17\x10\x01\x17"); err != nil {
		t.Fatal(err)
	}
	if err := await(t, sim.fail); !errors.Is(err, ErrInvalidEscape) {
		t.Fatal(err)
	}
	if got := await(t, sim.rx); !bytes.Equal(got, []byte{0x17, 0x01}) {
		t.Fatalf("RX = %x", got)
	}
	frame := []byte{0x01, 0x17, 0x10}
	if err := sim.Enqueue(frame); err != nil {
		t.Fatal(err)
	}
	clear(frame)
	exchange(t, tnc, "\x01 \x10\x01\x10\x17\x10\x10\x17", "\x01_XX\x00\x17")
	await(t, sim.accepted)
}

func TestSessionPollTimeoutReconnectDiscardsQueue(t *testing.T) {
	sim := runSimulation(t, 10*time.Millisecond)
	tnc := sim.attach(t)
	initializeSimulated(t, tnc, 'Y')
	await(t, sim.ready)
	exchange(t, tnc, "\x01OGG\x17", "\x01?packet\x17")
	if got := string(await(t, sim.rx)); got != "packet" {
		t.Fatalf("polled RX = %q", got)
	}
	exchange(t, tnc, "\x01OGG\x17", "")
	for i := 0; i < 32; i++ {
		if err := sim.Enqueue([]byte("stale")); err != nil {
			t.Fatal(err)
		}
	}
	if err := sim.Enqueue([]byte("overflow")); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if err := await(t, sim.fail); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := sim.Enqueue([]byte("offline")); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	tnc = sim.attach(t)
	initializeSimulated(t, tnc, 'N')
	await(t, sim.ready)
	// A replay would arrive before the first health request.
	exchange(t, tnc, "\x01OOP\x17", "\x01?interleaved\x17\x01OOPPA\x17")
	if got := string(await(t, sim.rx)); got != "interleaved" {
		t.Fatalf("RX during command = %q", got)
	}
	if err := sim.Enqueue([]byte("fresh")); err != nil {
		t.Fatal(err)
	}
	// The health tick may race the fresh submission. Accept either order.
	for {
		var head [2]byte
		if _, err := io.ReadFull(tnc, head[:]); err != nil {
			t.Fatal(err)
		}
		switch string(head[:]) {
		case "\x01O":
			exchange(t, tnc, "OP\x17", "\x01OOPPA\x17")
		case "\x01 ":
			exchange(t, tnc, "fresh\x17", "")
			return
		default:
			t.Fatalf("unexpected block header %x", head)
		}
	}
}

func TestSessionWriteTimeout(t *testing.T) {
	sim := runSimulation(t, time.Hour)
	sim.attach(t) // The peer never reads the recovery probe.
	if err := await(t, sim.fail); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestSessionRejectsWrongMode(t *testing.T) {
	sim := runSimulation(t, time.Hour)
	tnc := sim.attach(t)
	exchange(t, tnc, "\x01\x01OGG\x17", "\x01OGG\x00\x17")
	exchange(t, tnc, "\x01OOP\x17", "\x01OOPMO\x17")
	if err := await(t, sim.fail); err == nil {
		t.Fatal("wrong mode accepted")
	}
	if err := sim.Enqueue([]byte{1}); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
}

func TestSessionConcurrentEnqueueDuringClose(t *testing.T) {
	sim := runSimulation(t, time.Hour)
	tnc := sim.attach(t)
	initializeSimulated(t, tnc, 'N')
	await(t, sim.ready)
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Go(func() {
			for j := 0; j < 64; j++ {
				err := sim.Enqueue([]byte{1})
				if err != nil && !errors.Is(err, ErrOffline) && !errors.Is(err, ErrBusy) {
					t.Errorf("Enqueue returned %v", err)
				}
			}
		})
	}
	tnc.Close()
	workers.Wait()
	await(t, sim.fail)
}

func TestSessionPolledTXRequiresAckBeforeNextFrame(t *testing.T) {
	sim := runSimulation(t, 25*time.Millisecond)
	tnc := sim.attach(t)
	initializeSimulated(t, tnc, 'Y')
	await(t, sim.ready)
	if err := sim.Enqueue([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := sim.Enqueue([]byte("second")); err != nil {
		t.Fatal(err)
	}
	// A background poll may be scheduled ahead of the first data block.
	for {
		var head [2]byte
		if _, err := io.ReadFull(tnc, head[:]); err != nil {
			t.Fatal(err)
		}
		if string(head[:]) == "\x01 " {
			exchange(t, tnc, "first\x17", "")
			break
		}
		if string(head[:]) != "\x01O" {
			t.Fatalf("unexpected block header %x", head)
		}
		exchange(t, tnc, "GG\x17", "\x01OGG\x00\x17")
	}
	exchange(t, tnc, "\x01OGG\x17", "\x01?rx\x17")
	exchange(t, tnc, "\x01OGG\x17", "\x01OGG\x00\x17")
	exchange(t, tnc, "\x01OGG\x17", "\x01_XX\x00\x17")
	if got := string(await(t, sim.rx)); got != "rx" {
		t.Fatalf("polled RX while waiting for ACK = %q", got)
	}
	for {
		var head [2]byte
		if _, err := io.ReadFull(tnc, head[:]); err != nil {
			t.Fatal(err)
		}
		if string(head[:]) == "\x01 " {
			exchange(t, tnc, "second\x17", "")
			break
		}
		if string(head[:]) != "\x01O" {
			t.Fatalf("unexpected block header %x", head)
		}
		exchange(t, tnc, "GG\x17", "\x01OGG\x00\x17")
	}
	exchange(t, tnc, "\x01OGG\x17", "\x01_XX\x00\x17")
}

func TestSessionTXAckTimeout(t *testing.T) {
	sim := runSimulation(t, time.Hour)
	tnc := sim.attach(t)
	initializeSimulated(t, tnc, 'N')
	await(t, sim.ready)
	if err := sim.Enqueue([]byte("unconfirmed")); err != nil {
		t.Fatal(err)
	}
	exchange(t, tnc, "\x01 unconfirmed\x17", "")
	if err := await(t, sim.fail); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	select {
	case <-sim.accepted:
		t.Fatal("unacknowledged TX counted as accepted")
	default:
	}
}

func TestReceiveOnlyPollFailureAndRecovery(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		single bool
	}{
		{"single connection", true},
		{"simulated reconnect", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ports := make(chan Port, 2)
			firstHost, firstTNC := net.Pipe()
			defer firstHost.Close()
			defer firstTNC.Close()
			firstTNC.SetDeadline(time.Now().Add(4 * time.Second))
			ports <- firstHost

			ready := make(chan Firmware, 2)
			stats := make(chan SessionStats, 2)
			frames := make(chan []byte, 2)
			fail := make(chan error, 1)
			var openAttempts atomic.Int32
			session := NewSession(SessionConfig{
				Open: func(ctx context.Context) (Port, error) {
					openAttempts.Add(1)
					select {
					case p := <-ports:
						return p, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				},
				SingleConnection: scenario.single, RequirePTTInhibit: true,
				PollInterval: 15 * time.Millisecond, CommandTimeout: 250 * time.Millisecond,
				RetryMin: time.Millisecond,
				OnReady:  func(f Firmware) { ready <- f },
				OnError:  func(err error) { fail <- err },
				OnStats:  func(s SessionStats) { stats <- s },
				OnFrame:  func(f []byte) { frames <- f },
			})
			done := make(chan error, 1)
			go func() { done <- session.Run(ctx) }()
			initializeSimulatedDevice(t, firstTNC, 'Y', true)
			await(t, ready)
			exchange(t, firstTNC, "\x01OGG\x17", "\x01OGG\x00\x17")
			exchange(t, firstTNC, "\x01OGG\x17", "\x01?packet\x17")
			if got := string(await(t, frames)); got != "packet" {
				t.Fatalf("first RX = %q", got)
			}
			exchange(t, firstTNC, "\x01OGG\x17", "")
			st := await(t, stats)
			if st.Polls != 3 || st.IdlePolls != 1 || st.QueuedReplies != 1 || st.PollErrors != 1 ||
				st.PollTimeouts != 1 || st.RXBlocks != 1 || st.RXBytes != 6 || st.MaxRXPayload != 6 {
				t.Fatalf("unexpected first-connection metrics: %+v", st)
			}

			if scenario.single {
				if err := await(t, done); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("single attempt returned %v", err)
				}
				if openAttempts.Load() != 1 || session.Ready() {
					t.Fatal("single-attempt session reopened or stayed ready")
				}
				return
			}
			if err := await(t, fail); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if session.Ready() || !errors.Is(session.Enqueue([]byte("TX")), ErrReceiveOnly) {
				t.Fatal("receive-only session accepted TX or remained ready while disconnected")
			}
			secondHost, secondTNC := net.Pipe()
			defer secondHost.Close()
			defer secondTNC.Close()
			secondTNC.SetDeadline(time.Now().Add(4 * time.Second))
			ports <- secondHost
			// The first bytes on the new port must be framed Host Mode.
			initializeSimulatedDevice(t, secondTNC, 'Y', true)
			await(t, ready)
			exchange(t, secondTNC, "\x01OGG\x17", "\x01?recovered\x17")
			if got := string(await(t, frames)); got != "recovered" {
				t.Fatalf("post-reconnect RX = %q", got)
			}
			cancel()
			if err := await(t, done); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if openAttempts.Load() != 2 || session.Ready() {
				t.Fatal("expected the second port to close on cancellation")
			}
		})
	}
}

// A transmitting session must fail closed if the provisioned bench mode,
// PTT setting or polling mode is not the expected state.
func TestTXReadinessChecks(t *testing.T) {
	for _, tc := range []struct {
		name, host, xmit, poll string
		ready                  bool
	}{
		{"ready", "$01", "Y", "Y", true},
		{"wrong host", "$03", "Y", "Y", false},
		{"ptt disabled", "$01", "N", "Y", false},
		{"push mode", "$01", "Y", "N", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			host, peer := net.Pipe()
			defer peer.Close()
			peer.SetDeadline(time.Now().Add(4 * time.Second))
			ready := make(chan Firmware, 1)
			done := make(chan error, 1)
			s := NewSession(SessionConfig{
				RequireTXReady: true, SingleConnection: true,
				Open:    func(context.Context) (Port, error) { return host, nil },
				OnReady: func(f Firmware) { ready <- f },
			})
			go func() { done <- s.Run(ctx) }()
			for _, step := range []struct{ req, reply string }{
				{"\x01\x01OGG\x17", "\x01OGG\x00\x17"},
				{"\x01OOP\x17", "\x01OOPPA\x17"},
				{"\x01ORW\x17", "\x01ORWY\x17"},
				{"\x01OKI\x17", "\x01OKI$00\x17"},
				{"\x01OCE\x17", "\x01OCET\x17"},
				{"\x01OTR\x17", "\x01OTRN\x17"},
				{"\x01OHI\x17", "\x01OHIN\x17"},
				{"\x01OBE\x17", "\x01OBEE 0\x17"},
				{"\x01OHO\x17", "\x01OHO" + tc.host + "\x17"},
			} {
				exchange(t, peer, step.req, step.reply)
			}
			if tc.host == "$01" {
				exchange(t, peer, "\x01OXO\x17", "\x01OXO"+tc.xmit+"\x17")
				if tc.xmit == "Y" {
					exchange(t, peer, "\x01OHP\x17", "\x01OHP"+tc.poll+"\x17")
				}
			}
			if tc.ready {
				exchange(t, peer, "\x01OAE$0006\x17", "\x01OAE\x00\x17")
				for _, v := range []string{"$93", "$12", "$01"} {
					exchange(t, peer, "\x01OMM\x17", "\x01OMM"+v+"\x17")
				}
				await(t, ready)
				cancel()
				if err := await(t, done); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			} else if err := await(t, done); err == nil || s.Ready() {
				t.Fatalf("unsafe state accepted: %v", err)
			}
		})
	}
}

func TestReadOnlyRawProfileDoesNotSetAddress(t *testing.T) {
	host, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan Firmware, 1)
	done := make(chan error, 1)
	s := NewSession(SessionConfig{Open: func(context.Context) (Port, error) { return shortPort{host}, nil }, SingleConnection: true, RequirePTTInhibit: true, RequireHost01: true, SkipFirmwareQuery: true, PollInterval: time.Hour, OnReady: func(f Firmware) { ready <- f }})
	go func() { done <- s.Run(ctx) }()
	for _, step := range []struct{ request, response string }{
		{"\x01\x01OGG\x17", "\x01OGG\x00\x17"}, {"\x01OOP\x17", "\x01OOPPA\x17"}, {"\x01ORW\x17", "\x01ORWY\x17"}, {"\x01OKI\x17", "\x01OKI$00\x17"}, {"\x01OCE\x17", "\x01OCET\x17"}, {"\x01OTR\x17", "\x01OTRN\x17"}, {"\x01OHI\x17", "\x01OHIN\x17"}, {"\x01OBE\x17", "\x01OBEE 0\x17"}, {"\x01OXO\x17", "\x01OXON\x17"}, {"\x01OHO\x17", "\x01OHO$01\x17"}, {"\x01OHP\x17", "\x01OHPY\x17"}} {
		exchange(t, peer, step.request, step.response)
	}
	await(t, ready)
	cancel()
	if err := await(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("stop: %v", err)
	}
}
