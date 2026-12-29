package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"radiodeck/internal/aea"
 "radiodeck/internal/bbs"
	"radiodeck/internal/aeaserial"
	"radiodeck/internal/core"
	"radiodeck/internal/nativeax25"
	"strings"
	"sync"
)

type nativeRun struct {
	session *nativeax25.Session
	done    chan struct{}
	ready   chan struct{}
	err     error
}
type nativeManager struct {
	lifetime context.Context
	mu       sync.Mutex
	core     *core.Core
	device   string
	baud     int
	fixed    bool
	allowTX  bool
	call     string
	peer     string
 mailbox *bbs.Store
	current  *nativeRun
	open     func(context.Context) (aea.Port, error)
}

func (m *nativeManager) start(ctx context.Context) error {
	r := &nativeRun{done: make(chan struct{}), ready: make(chan struct{})}
	runCtx, stop := context.WithCancel(m.lifetime)
    var worker *mailboxWorker
    if m.mailbox != nil {
        worker = newMailboxWorker(runCtx,m.core,m.mailbox)
    }
    r.session = nativeax25.New(nativeax25.Config{AllowTX: m.allowTX, MYCALL: m.call, Peer: m.peer, OpenBBS: m.mailbox != nil && m.peer == "", Open: func(ctx context.Context) (aea.Port, error) {
		if m.open != nil {
			return m.open(ctx)
		}
		return aeaserial.OpenWithLineMode(ctx, m.device, m.baud, m.fixed)
	}, Event: func(e nativeax25.Event) {
		switch e.Kind {
		case "waiting":
            m.core.SetInitError(e.Text)
		case "ready":
            m.core.SetInitError("")
			m.core.Settings(e.Text)
			m.core.HardwareState("polling")
			close(r.ready)
		case "offline":
			m.core.HardwareState("stopped")
			m.core.NativeEvent(0, "offline", e.Text, 0)
		default:
			m.core.NativeEvent(e.Channel, e.Kind, e.Text, e.Outstanding)
        }
        if worker != nil { worker.event(e) }
	}})
	m.current = r
	m.core.SetInitError("")
	m.core.HardwareState("opening")
	if worker != nil { go worker.run(r.session) }
    go func() {
		defer close(r.done)
        defer stop()
        defer func(){ if worker != nil { stop(); <-worker.done } }()
        r.err = r.session.Run(runCtx)
		if r.err != nil && runCtx.Err() == nil && !errors.Is(r.err, nativeax25.ErrReleased) {
			m.core.HardwareState("stopped")
			m.core.NativeEvent(0, "offline", r.err.Error(), 0)
			m.core.SetInitError(r.err.Error())
			log.Printf("native AX.25: %v", r.err)
		}
	}()
	select {
	case <-r.ready:
		return nil
	case <-r.done:
		if r.err != nil {
			return r.err
		}
		return errors.New("TNC-Sitzung beendet")
	case <-ctx.Done():
		stop()
		<-r.done
		return ctx.Err()
	}
}
func (m *nativeManager) action(ctx context.Context, ch int, kind, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mode := strings.Split(text, ":")[0]
	// Never reopen a failed session for a queued ARM or a terminal action.
	if m.current == nil {
		if kind != "tnc-mode" || mode != "rx" {
			return aea.ErrOffline
		}
		return m.start(ctx)
	}
	select {
	case <-m.current.done:
		if kind != "tnc-mode" || mode != "rx" {
			return aea.ErrOffline
		}
		if errors.Is(m.current.err, nativeax25.ErrProfileMismatch) {
			if !strings.HasSuffix(text, ":confirm") {
				return nativeax25.ErrConfirmationRequired
			}
			if err := m.prepareProfile(ctx); err != nil {
				m.core.SetInitError(err.Error())
				return err
			}
		}
		return m.start(ctx)
	default:
	}
	err := m.current.session.Action(ctx, ch, kind, text)
	if err != nil {
		return err
	}
	if kind == "tnc-mode" && mode == "standalone" {
		select {
		case <-m.current.done:
			if !errors.Is(m.current.err, nativeax25.ErrReleased) {
				return fmt.Errorf("Freigabe unsicher: %v", m.current.err)
			}
			m.core.Released()
		case <-ctx.Done():
			return errors.New("Freigabe nicht bestätigt")
		}
	}
	return nil
}
func startNative(ctx context.Context, c *core.Core, cfg config) func() {
	m := &nativeManager{lifetime: ctx, core: c, device: cfg.device, baud: cfg.baud, fixed: cfg.fixedRTS, call: cfg.mycall, allowTX: cfg.nativeTX, peer: cfg.peer, mailbox: cfg.mailbox}
	c.SetNativeAction(m.action)
	m.mu.Lock()
	go func() {
		defer m.mu.Unlock()
		m.start(ctx)
	}()
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.current != nil {
			<-m.current.done
		}
	}
}

// prepareProfile runs only after an operator confirms a profile transition.
func (m *nativeManager) prepareProfile(ctx context.Context) error {
	var p aea.Port
	var err error
	if m.open != nil {
		p, err = m.open(ctx)
	} else {
		p, err = aeaserial.OpenWithLineMode(ctx, m.device, m.baud, m.fixed)
	}
	if err != nil {
		return err
	}
	defer p.Close()
	d, ok := p.(aea.DiagnosticPort)
	if !ok {
		return errors.New("Serieller Port unterstützt keine Lese-Fristen")
	}
	return aea.SwitchProfile(ctx, d, "native-ax25")
}
