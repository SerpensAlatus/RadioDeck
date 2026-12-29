package aea

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// State describes the supervisor phase. Polling and push are the only
// initialized states. Resync always uses a new reader and an empty queue.
type State string

const (
	Stopped    State = "stopped"
	Opening    State = "opening"
	Bootstrap  State = "bootstrap"
	Resync     State = "resync"
	Verifying  State = "verifying"
	Polling    State = "polling"
	Push       State = "push"
	Recovering State = "recovering"
)

func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Session) transition(next State) {
	s.mu.Lock()
	s.state = next
	s.mu.Unlock()
	if notify := s.cfg.OnState; notify != nil {
		notify(next)
	}
}

var ErrTerminal = errors.New("aea: terminal prompt outside Host Mode, check device mode")

// Track only metadata, never mailbox contents. One reader updates this
// before publishing events so a stalled event consumer is distinguishable
// from a silent serial line.
type wireTrace struct {
	mu sync.Mutex
	snapshot
	prompt int
}
type snapshot struct {
	bytes, noise, blocks, invalid uint64
	last                          time.Time
	lastCTL                       byte
	partial                       bool
}

func (w *wireTrace) sample() snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snapshot
}

func (w *wireTrace) record(b byte, outside, partial bool, block *Block, err error) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bytes++
	w.last = time.Now()
	w.partial = partial
	if outside {
		w.noise++
		const prompt = "cmd:"
		if b == prompt[w.prompt] {
			w.prompt++
		} else if b == 'c' {
			w.prompt = 1
		} else {
			w.prompt = 0
		}
		if w.prompt == len(prompt) {
			return true
		}
	} else {
		w.prompt = 0
	}
	if block != nil {
		w.blocks++
		w.lastCTL = block.Control
	}
	if err != nil {
		w.invalid++
	}
	return false
}

func (c *connection) ggFailure(start time.Time, before snapshot, cause error) error {
	after := c.trace.sample()
	age := "never"
	if !after.last.IsZero() {
		age = time.Since(after.last).Round(time.Millisecond).String()
	}
	ctl := "none"
	if after.blocks > before.blocks {
		ctl = fmt.Sprintf("%02x", after.lastCTL)
	}

	return fmt.Errorf("aea: reply to GG: %w (state=%s elapsed=%s write=complete rx_bytes=%d outside=%d partial=%t blocks=%d last_ctl=%s decode_errors=%d last_rx_age=%s events=%d/%d terminal=%t)",
		cause, c.session.State(), time.Since(start).Round(time.Millisecond), after.bytes-before.bytes, after.noise-before.noise, after.partial, after.blocks-before.blocks, ctl, after.invalid-before.invalid, age, len(c.events), cap(c.events), errors.Is(cause, ErrTerminal))
}
