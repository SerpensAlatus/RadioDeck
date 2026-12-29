// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

package aea

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrReceiveOnly = errors.New("aea: session is receive-only")
	ErrOffline     = errors.New("aea: session offline")
	ErrBusy        = errors.New("aea: transmit queue full")
	ErrEmptyFrame  = errors.New("aea: empty RAWHDLC frame")
)

// Port must support concurrent Read and Write. Close interrupts pending I/O and
// SetWriteDeadline bounds all writes, including partial-write retries.
type Port interface {
	io.ReadWriteCloser
	SetWriteDeadline(time.Time) error
}

// Firmware contains the packed BCD release date bytes from the firmware ROM
// (§4.12), in year, month, day order.
type Firmware [3]byte

func (f Firmware) String() string {
	return fmt.Sprintf("%02x-%02x-%02x", f[0], f[1], f[2])
}

// SessionConfig supplies the transport and optional synchronous observers.
// Observers run on the session goroutine and should return promptly.
type SessionConfig struct {
	OnState           func(State)
	Profile           Profile
	OnMonitor         func([]byte)
	OnMailDrop        func([]byte)
	OnNativeBlock     func(Block)
	OnMailDropEnabled func(bool)
	OnLocalAck        func(MailDropAction)
	OnLocalReject     func(MailDropAction, byte)
	OnMonitorSettings func(MonitorSettings)
	// SingleConnection stops on an open or link failure instead of reconnecting.
	SingleConnection bool
	// OnStats observes cumulative counters about once a minute and at close.
	OnStats func(SessionStats)
	Open    func(context.Context) (Port, error)
	// AutoBaud selects one receive-only bootstrap on the first open.
	// The operator must first confirm the device is waiting for AUTOBAUD.
	AutoBaud bool
	// RequirePTTInhibit verifies XMITOK OFF before opening a receive-only session.
	RequirePTTInhibit bool
	// RequireTXReady checks the provisioned HOST $01, XMITOK and HPOLL
	// before allowing a transmitting RAWHDLC session to become ready.
	RequireTXReady bool
	// SkipFirmwareQuery avoids changing the TNC ADDRESS pointer.
	SkipFirmwareQuery bool
	// RequireHost01 verifies the expected host and polling profile.
	RequireHost01 bool
	OnReady       func(Firmware)
	OnFrame       func([]byte)
	// OnTXAccepted reports a documented data acknowledgement, not RF emission.
	OnTXAccepted    func()
	OnError         func(error)
	CommandTimeout  time.Duration
	TransmitTimeout time.Duration
	PollInterval    time.Duration
	HealthInterval  time.Duration
	RetryMin        time.Duration
	RetryMax        time.Duration
}

// SessionStats describes one initialized connection. Queue depths are
// samples of the host decoder's event queue, not the TNC's internal buffer.
type SessionStats struct {
	MonitorBlocks, MailDropBlocks, OtherNativeBlocks          uint64
	Polled                                                    bool
	Polls, IdlePolls, QueuedReplies, PollErrors, PollTimeouts uint64
	MaxPollLatency                                            time.Duration
	RXBlocks, RXBytes, DecoderErrors                          uint64
	MaxRXPayload, PeakReadQueue, ReadQueueCapacity            int
	ReadQueueFull                                             uint64
}

// Session supervises one manually provisioned PK-232. Run owns the port,
// decoder, and command sequencing. Enqueue can be called concurrently.
type Session struct {
	state       State
	cfg         SessionConfig
	mu          sync.Mutex
	running     bool
	tx          chan []byte
	local       chan MailDropAction
	errors      atomic.Uint64
	lastReply   string
	lastReplyAt time.Time
}

// Diagnostics is a bounded snapshot of session errors and the last control reply.
// Data blocks are excluded because they may contain private packet payloads.
func (s *Session) Diagnostics() (uint64, string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errors.Load(), s.lastReply, s.lastReplyAt
}

func (s *Session) recordReply(b *Block) {
	if b == nil || (b.Control != ControlCommand && b.Control != ControlStatus) {
		return
	}
	payload := b.Payload
	if len(payload) > 32 {
		payload = payload[:32]
	}
	s.mu.Lock()
	s.lastReply = fmt.Sprintf("%02X %X", b.Control, payload)
	s.lastReplyAt = time.Now()
	s.mu.Unlock()
}

func NewSession(cfg SessionConfig) *Session {
	for _, setting := range []struct {
		value    *time.Duration
		fallback time.Duration
	}{
		{&cfg.CommandTimeout, 2 * time.Second},
		{&cfg.TransmitTimeout, 5 * time.Second},
		{&cfg.PollInterval, 100 * time.Millisecond},
		{&cfg.HealthInterval, 5 * time.Second},
		{&cfg.RetryMin, time.Second},
		{&cfg.RetryMax, 30 * time.Second},
	} {
		if *setting.value <= 0 {
			*setting.value = setting.fallback
		}
	}
	cfg.RetryMax = max(cfg.RetryMin, cfg.RetryMax)
	return &Session{cfg: cfg, state: Stopped}
}

// Ready reports whether initialization succeeded on the current connection.
func (s *Session) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tx != nil
}

// Enqueue copies one AX.25 frame without FCS into the current connection's
// queue. Success means queued locally. The queue is discarded on disconnect.
func (s *Session) Enqueue(frame []byte) error {
	if s.cfg.Profile == AX25MBX || s.cfg.AutoBaud || s.cfg.RequirePTTInhibit {
		return ErrReceiveOnly
	}
	if len(frame) == 0 {
		return ErrEmptyFrame
	}
	wire, err := EncodeHostBlock(Block{ControlRawTX, frame})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tx == nil {
		return ErrOffline
	}
	select {
	case s.tx <- wire:
		return nil
	default:
		return ErrBusy
	}
}

// Run supervises connections until ctx is canceled. Recoverable errors go
// to OnError. Run must have a single active caller.
func (s *Session) Run(ctx context.Context) error {
	if s.cfg.Profile != RAWHDLC && s.cfg.Profile != AX25MBX {
		return fmt.Errorf("aea: unknown profile %q", s.cfg.Profile)
	}
	if s.cfg.Profile == AX25MBX && s.cfg.AutoBaud {
		return errors.New("aea: RAWHDLC bootstrap incompatible with AX25-MBX")
	}
	if s.cfg.RequireTXReady && (s.cfg.Profile != RAWHDLC || s.cfg.AutoBaud || s.cfg.RequirePTTInhibit) {
		return errors.New("aea: incompatible TX readiness configuration")
	}
	if s.cfg.Open == nil {
		return errors.New("aea: missing transport opener")
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errors.New("aea: session already running")
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	defer s.transition(Stopped)
	backoff := s.cfg.RetryMin
	autoBaud := s.cfg.AutoBaud
	for ctx.Err() == nil {
		s.transition(Opening)
		port, err := s.cfg.Open(ctx)
		if err == nil {
			if autoBaud {
				s.transition(Bootstrap)
				if err := startAutoBaud(ctx, port); err != nil {
					_ = port.Close()
					return fmt.Errorf("aea: AUTOBAUD bootstrap: %w", err)
				}
				autoBaud = false
			}
			var ready bool
			ready, err = s.serve(ctx, port)
			if ready {
				backoff = s.cfg.RetryMin
			}
		}
		if ctx.Err() != nil {
			break
		}
		if s.cfg.SingleConnection || errors.Is(err, ErrTerminal) {
			return err
		}
		s.transition(Recovering)
		s.report(err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff += min(backoff, s.cfg.RetryMax-backoff)
	}
	return ctx.Err()
}

func startAutoBaud(ctx context.Context, port Port) error {
	deadlinePort, ok := port.(DiagnosticPort)
	if !ok {
		return errors.New("AUTOBAUD requires read deadlines")
	}
	return bootstrapAutoBaud(ctx, deadlinePort)
}

func (s *Session) report(err error) {
	if err != nil {
		s.errors.Add(1)
	}
	if s.cfg.OnError != nil {
		s.cfg.OnError(err)
	}
}

type readEvent struct {
	block *Block
	err   error
	fatal bool
}

type connection struct {
	// GG may return local mail before HO, RW and XO have been checked.
	pendingMail []Block
	trace       *wireTrace
	port        Port
	events      <-chan readEvent
	session     *Session
	ready       bool
	txStatus    *Block
	stats       SessionStats
}

func (s *Session) serve(ctx context.Context, port Port) (bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	closePort := sync.OnceFunc(func() { _ = port.Close() })
	stopClose := context.AfterFunc(ctx, closePort)
	defer stopClose()
	events := make(chan readEvent, 16)
	var readPeak atomic.Int32
	var readFull atomic.Uint64
	trace := new(wireTrace)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		readBlocks(ctx, port, events, &readPeak, &readFull, trace)
	}()
	defer func() {
		s.mu.Lock()
		s.tx = nil
		s.local = nil
		s.mu.Unlock()
		cancel()
		closePort()
		<-readerDone
	}()
	c := connection{trace: trace, port: port, events: events, session: s}
	firmware, polled, err := c.initialize(ctx)
	if err != nil {
		return false, fmt.Errorf("aea: initialize: %w", err)
	}

	queue := make(chan []byte, 32)
	s.mu.Lock()
	s.tx = queue
	var local chan MailDropAction
	if s.cfg.Profile == AX25MBX {
		local = make(chan MailDropAction, 1)
		s.local = local
	}
	s.mu.Unlock()
	c.ready = true
	c.stats.Polled = polled
	var statsTick <-chan time.Time
	reportStats := func() {
		c.stats.PeakReadQueue = int(readPeak.Load())
		c.stats.ReadQueueCapacity = cap(events)
		c.stats.ReadQueueFull = readFull.Load()
		s.cfg.OnStats(c.stats)
	}
	if s.cfg.OnStats != nil {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		statsTick = ticker.C
		defer reportStats()
	}
	if polled {
		s.transition(Polling)
	} else {
		s.transition(Push)
	}
	if s.cfg.OnReady != nil {
		s.cfg.OnReady(firmware)
	}

	for _, b := range c.pendingMail {
		c.nativeBlock(b)
	}
	c.pendingMail = nil
	interval := s.cfg.HealthInterval
	if polled {
		interval = s.cfg.PollInterval
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()

	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case e := <-events:
			if e.fatal {
				return true, e.err
			}
			c.dispatch(e)
		case action := <-local:
			if err := c.localMail(ctx, action); err != nil {
				return true, fmt.Errorf("aea: local MailDrop: %w", err)
			}
		case wire := <-queue:
			if err := c.transmit(ctx, wire, polled); err != nil {
				return true, fmt.Errorf("aea: RAWHDLC TX: %w", err)
			}
		case <-statsTick:
			reportStats()
		case <-tick.C:
			if polled {
				err = c.poll(ctx)
			} else {
				err = c.expect(ctx, "OP", "PA")
			}
			if err != nil {
				return true, err
			}
		}
	}
	return true, ctx.Err()
}

func readBlocks(ctx context.Context, port io.Reader, events chan<- readEvent, peak *atomic.Int32, full *atomic.Uint64, trace *wireTrace) {
	emit := func(e readEvent) bool {
		if len(events) == cap(events) {
			full.Add(1)
		}
		select {
		case events <- e:
			depth := int32(len(events))
			if depth > peak.Load() {
				peak.Store(depth)
			}
			return true
		case <-ctx.Done():
			return false
		}
	}
	var decoder Decoder
	var buf [512]byte
	emptyReads := 0
	for {
		n, err := port.Read(buf[:])
		if n == 0 && err == nil {
			// A broken transport may return immediately without progress. Avoid
			// spinning a CPU core and reconnect if the condition persists.
			emptyReads++
			if emptyReads >= 10 {
				emit(readEvent{err: io.ErrNoProgress, fatal: true})
				return
			}
			timer := time.NewTimer(10 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		emptyReads = 0
		for _, b := range buf[:n] {
			outside := decoder.state == seekingHeader && b != soh
			block, decodeErr := decoder.Push(b)
			if trace.record(b, outside, decoder.state != seekingHeader, block, decodeErr) {
				emit(readEvent{fatal: true, err: ErrTerminal})
				return
			}
			if (block != nil || decodeErr != nil) && !emit(readEvent{block: block, err: decodeErr}) {
				return
			}
		}
		if err != nil {
			emit(readEvent{err: errors.Join(err, decoder.Finish()), fatal: true})
			return
		}
	}
}

func (c *connection) write(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(c.session.cfg.CommandTimeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := c.port.SetWriteDeadline(deadline); err != nil {
		return err
	}
	for len(data) > 0 {
		n, err := c.port.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func (c *connection) dispatch(e readEvent) {
	c.session.recordReply(e.block)
	if e.err != nil {
		c.stats.DecoderErrors++
		c.session.report(e.err)
		return
	}
	if c.session.cfg.Profile == AX25MBX && e.block.Control != ControlStatus {
		if c.ready {
			c.nativeBlock(*e.block)
		} else if e.block.Control == ControlMailDropRX {
			if len(c.pendingMail) < cap(c.events) {
				c.pendingMail = append(c.pendingMail, *e.block)
			} else {
				c.session.report(errors.New("aea: pre-verification MailDrop buffer full"))
			}
		}
		return
	}
	switch e.block.Control {
	case ControlRawRX:
		if c.ready && len(e.block.Payload) != 0 {
			c.stats.RXBlocks++
			c.stats.RXBytes += uint64(len(e.block.Payload))
			c.stats.MaxRXPayload = max(c.stats.MaxRXPayload, len(e.block.Payload))
			if c.session.cfg.OnFrame != nil {
				c.session.cfg.OnFrame(e.block.Payload)
			}
		}
	case ControlStatus:
		c.txStatus = e.block
		if string(e.block.Payload) != "XX\x00" {
			c.session.report(fmt.Errorf("aea: status %x", e.block.Payload))
		}
	}
}

// Transmit one block at a time as described in §4.4. An uncertain
// outcome tears down the connection and drops the remaining queue.
func (c *connection) transmit(ctx context.Context, wire []byte, polled bool) error {
	ctx, cancel := context.WithTimeout(ctx, c.session.cfg.TransmitTimeout)
	defer cancel()
	c.txStatus = nil
	if err := c.write(ctx, wire); err != nil {
		return err
	}

	var poll <-chan time.Time
	if polled {
		ticker := time.NewTicker(c.session.cfg.PollInterval)
		defer ticker.Stop()
		poll = ticker.C
	}
	for c.txStatus == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case e := <-c.events:
			if e.fatal {
				return e.err
			}
			c.dispatch(e)
		case <-poll:
			if err := c.poll(ctx); err != nil {
				return err
			}
		}
	}
	if c.txStatus == nil {
		return fmt.Errorf("data acknowledgment: %w", ctx.Err())
	}
	if string(c.txStatus.Payload) != "XX\x00" {
		return fmt.Errorf("data acknowledgment: unexpected status %x", c.txStatus.Payload)
	}
	if c.session.cfg.OnTXAccepted != nil {
		c.session.cfg.OnTXAccepted()
	}
	return nil
}

func (c *connection) poll(ctx context.Context) error {
	start := time.Now()
	reply, err := c.command(ctx, "GG", false)
	if ctx.Err() != nil {
		return err
	}
	c.stats.Polls++
	c.stats.MaxPollLatency = max(c.stats.MaxPollLatency, time.Since(start))
	switch {
	case err != nil:
		c.stats.PollErrors++
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
			c.stats.PollTimeouts++
		}
	case reply == nil:
		c.stats.QueuedReplies++
	default:
		c.stats.IdlePolls++
	}
	return err
}

// command uses the §4.2 command format. GG is special because a queued
// block may replace the normal 4F GG 00 reply (§4.4.1).
func (c *connection) command(ctx context.Context, command string, recoverHost bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.session.cfg.CommandTimeout)
	defer cancel()
	wire, err := EncodeHostBlock(Block{ControlCommand, []byte(command)})
	if err != nil {
		return nil, err
	}
	start := time.Now()
	var before snapshot
	if command == "GG" {
		before = c.trace.sample()
	}
	if recoverHost {
		wire = append([]byte{soh}, wire...) // §4.1.6
	}
	if err := c.write(ctx, wire); err != nil {
		return nil, fmt.Errorf("aea: write %s: %w", command, err)
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case e := <-c.events:
			if e.fatal {
				if command == "GG" && errors.Is(e.err, ErrTerminal) {
					return nil, c.ggFailure(start, before, e.err)
				}
				return nil, e.err
			}
			c.session.recordReply(e.block)
			if e.block == nil {
				c.dispatch(e)
				continue
			}
			b := e.block
			if b.Control == ControlCommand && len(b.Payload) >= 2 && string(b.Payload[:2]) == command[:2] {
				value := b.Payload[2:]
				if command == "GG" && string(value) != "\x00" {
					return nil, fmt.Errorf("aea: unexpected poll response %x", value)
				}
				return value, nil
			}
			c.dispatch(e)
			if command == "GG" && (isPollBlock(b.Control) || (c.session.cfg.Profile == AX25MBX && b.Control == ControlMailDropRX)) {
				return nil, nil
			}
		}
	}
	if command == "GG" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, c.ggFailure(start, before, ctx.Err())
	}
	return nil, fmt.Errorf("aea: reply to %s: %w", command, ctx.Err())
}

// General queued reply types from §4.4.1.
func isPollBlock(ctl byte) bool {
	return ctl == ControlEcho || ctl == ControlRawRX || ctl == ControlStatus ||
		ctl >= 0x30 && ctl <= 0x39 || ctl >= 0x40 && ctl <= 0x49 ||
		ctl >= 0x50 && ctl <= 0x59
}

func (c *connection) expect(ctx context.Context, command, want string) error {
	reply, err := c.command(ctx, command, false)
	if err != nil {
		return err
	}
	if !matchesSetting(command, reply, want) {
		return fmt.Errorf("aea: %s returned %q (%x), expected %q", command, reply, reply, want)
	}
	return nil
}

// The PK-232MBX manual (KISS command) defines $00 for disabled KISS.
func matchesSetting(command string, reply []byte, want string) bool {
	return string(reply) == want || (command == "KI" && want == "N" && string(reply) == "$00")
}

func (c *connection) initialize(ctx context.Context) (Firmware, bool, error) {
	c.session.transition(Resync)
	if _, err := c.command(ctx, "GG", true); err != nil {
		return Firmware{}, false, err
	}
	c.session.transition(Verifying)
	if c.session.cfg.Profile == AX25MBX {
		if err := c.verifyMBX(ctx); err != nil {
			return Firmware{}, false, err
		}
	} else {
		// §4.2.2 mnemonics, §4.3.1 query replies, §4.3.2 Packet opmode,
		// and §4.6 configuration. Verify the manually provisioned device.
		for _, check := range []struct{ command, want string }{
			{"OP", "PA"}, {"RW", "Y"}, {"KI", "N"}, {"CE", "T"},
			{"TR", "N"}, {"HI", "N"}, {"BE", "E 0"},
		} {
			if err := c.expect(ctx, check.command, check.want); err != nil {
				return Firmware{}, false, err
			}
		}
		if c.session.cfg.AutoBaud || c.session.cfg.RequirePTTInhibit {
			if err := c.expect(ctx, "XO", "N"); err != nil {
				return Firmware{}, false, err
			}
		}
		if c.session.cfg.RequireTXReady || c.session.cfg.RequireHost01 {
			if err := c.expect(ctx, "HO", "$01"); err != nil {
				return Firmware{}, false, err
			}
		}
		if c.session.cfg.RequireTXReady {
			if err := c.expect(ctx, "XO", "Y"); err != nil {
				return Firmware{}, false, err
			}
		}
	}
	poll, err := c.command(ctx, "HP", false)
	if err != nil {
		return Firmware{}, false, err
	}
	if string(poll) != "Y" && string(poll) != "N" {
		return Firmware{}, false, fmt.Errorf("aea: unexpected HP value %x", poll)
	}
	if (c.session.cfg.RequireTXReady || c.session.cfg.RequireHost01) && string(poll) != "Y" {
		return Firmware{}, false, errors.New("aea: transmitting session requires HPOLL ON")
	}
	if c.session.cfg.SkipFirmwareQuery {
		return Firmware{}, string(poll) == "Y", nil
	}
	firmware, err := c.readFirmware(ctx)
	return firmware, string(poll) == "Y", err
}

func (c *connection) readFirmware(ctx context.Context) (Firmware, error) {
	return readFirmware(ctx, func(ctx context.Context, mnemonic string) ([]byte, error) {
		return c.command(ctx, mnemonic, false)
	})
}

func readFirmware(ctx context.Context, command func(context.Context, string) ([]byte, error)) (Firmware, error) {
	// §4.9.1: set ADDRESS, then use argument-free MEMORY to read
	// consecutive locations. §4.12: release date begins at ROM $0006.
	ack, err := command(ctx, "AE$0006")
	if err != nil {
		return Firmware{}, err
	}
	if string(ack) != "\x00" {
		return Firmware{}, fmt.Errorf("aea: unexpected ADDRESS reply %x", ack)
	}
	var date Firmware
	for i := range date {
		reply, err := command(ctx, "MM")
		if err != nil {
			return Firmware{}, err
		}
		// Query values follow terminal format (§4.3.1). Require a
		// printable hexadecimal byte to distinguish it from error codes.
		if len(reply) < 2 || len(reply) > 3 || reply[0] != '$' {
			return Firmware{}, fmt.Errorf("aea: unexpected MEMORY reply %x", reply)
		}
		n, err := strconv.ParseUint(string(reply[1:]), 16, 8)
		if err != nil {
			return Firmware{}, fmt.Errorf("aea: invalid MEMORY reply %q: %w", reply, err)
		}
		date[i] = byte(n)
	}
	if _, err := time.Parse("06-01-02", date.String()); err != nil {
		return Firmware{}, fmt.Errorf("aea: invalid firmware date %s: %w", date, err)
	}
	return date, nil
}
