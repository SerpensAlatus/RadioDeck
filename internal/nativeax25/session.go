// Package nativeax25 implements the PK-232's TNC-owned Packet host profile.
// It never replays operations after failure. The optional test peer selects a supervised 1200 Bd link.
package nativeax25

import (
	"context"
	"errors"
	"fmt"
	"io"
	"radiodeck/internal/aea"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Event struct {
	Channel     int
	Kind, Text  string
	Outstanding int
}
type Config struct {
	Open    func(context.Context) (aea.Port, error)
	AllowTX bool
	MYCALL  string
	Peer    string // optional direct, supervised 1200 Bd terminal session
	OpenBBS bool // accept any callsign after explicit ARM
	Event   func(Event)
	Poll    time.Duration
	Timeout time.Duration
}
type action struct {
	ctx        context.Context
	channel    int
	kind, text string
	result     chan error
}
type Session struct {
	cfg      Config
	mu       sync.Mutex
	requests chan action
	done     chan struct{}
}

func New(c Config) *Session {
	if c.MYCALL == "" {
		c.MYCALL = "N0CALL"
	}
	if c.Poll <= 0 {
		c.Poll = 100 * time.Millisecond
	}
	if c.Timeout <= 0 {
		c.Timeout = 3 * time.Second
	}
	return &Session{cfg: c}
}

var callsign = regexp.MustCompile(`^[A-Z0-9]{1,6}(-([0-9]|1[0-5]))?$`)

func path(s string) (string, error) {
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return "", errors.New("ungültige Zeichen im Pfad")
		}
	}
	s = strings.ToUpper(strings.TrimSpace(s))
	fields := strings.Fields(strings.ReplaceAll(s, ",", " "))
	if len(fields) == 0 {
		return "", errors.New("Rufzeichen fehlt")
	}
	if len(fields) > 1 && fields[1] == "VIA" {
		fields = append(fields[:1], fields[2:]...)
	}
	if len(fields) > 9 {
		return "", errors.New("zu viele Digipeater")
	}
	for _, f := range fields {
		if !callsign.MatchString(f) {
			return "", fmt.Errorf("ungültiges Rufzeichen %q", f)
		}
	}
	if len(fields) == 1 {
		return fields[0], nil
	}
	return fields[0] + " VIA " + strings.Join(fields[1:], ","), nil
}
func (s *Session) Action(ctx context.Context, ch int, kind, text string) error {
	if ch < 0 || ch > 9 {
		return errors.New("ungültiger Kanal")
	}
	if !s.cfg.AllowTX && !(kind == "tnc-mode" && (text == "rx" || text == "rx:confirm")) {
		return errors.New("HF-Aktionen sind nicht freigegeben")
	}
	switch kind {
	case "connect":
		var err error
		text, err = path(text)
		if err != nil {
			return err
		}
	case "bbs-send":
        peer, reply, ok := strings.Cut(text, "\n")
        if !ok || !callsign.MatchString(peer) || len(reply) == 0 || len(reply) > 240 || strings.ContainsAny(reply, "\x00\r\n") {
            return errors.New("invalid mailbox reply")
        }
    case "send":
        if (s.cfg.Peer != "" || s.cfg.OpenBBS) && (len(text) > 255 || strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\x00\r\n")) {
			return errors.New("Eine Chatzeile mit maximal 255 Byte eingeben")
		}
		if len(text) == 0 || len([]byte(text)) > 330 {
			return errors.New("Datenlänge muss 1 bis 330 Byte sein")
		}
	case "disconnect", "tnc-mode":
	default:
		return errors.New("unbekannte Aktion")
	}
	s.mu.Lock()
	q, done := s.requests, s.done
	s.mu.Unlock()
	if q == nil {
		return aea.ErrOffline
	}
	a := action{ctx, ch, kind, text, make(chan error, 1)}
	select {
	case q <- a:
	case <-done:
		return aea.ErrOffline
	case <-ctx.Done():
		return ctx.Err()
	default:
		return aea.ErrBusy
	}
	select {
	case err := <-a.result:
		return err
	case <-done:
		select {
		case err := <-a.result:
			return err
		default:
		}
		return errors.New("Sitzung beendet; Ergebnis ungewiss")
	case <-ctx.Done():
		return errors.New("Zeitüberschreitung; Ergebnis ungewiss")
	}
}
func (s *Session) emit(e Event) {
	if s.cfg.Event != nil {
		s.cfg.Event(e)
	}
}

type incoming struct {
	b   *aea.Block
	err error
}
type conn struct {
	s       *Session
	p       aea.Port
	events  <-chan incoming
	ready   bool
	mode    string
	release bool
	refresh [10]bool // status requests following a link message
}

func (s *Session) Run(ctx context.Context) error {
	if s.cfg.OpenBBS && s.cfg.Peer != "" { return errors.New("open BBS and test peer are mutually exclusive") }
	if s.cfg.Peer != "" {
		if err := ValidatePeer(s.cfg.MYCALL, s.cfg.Peer); err != nil {
			return err
		}
	}
	if s.cfg.Open == nil {
		return errors.New("missing transport")
	}
	p, err := s.cfg.Open(ctx)
	if err != nil {
		return err
	}
	defer p.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { p.Close() })
	defer stop()
	ev := make(chan incoming, 16)
	go reader(ctx, p, ev)
	c := conn{s: s, p: p, events: ev, mode: "unknown"}
	for _, v := range []struct{ q, w string }{{"OP", "PA"}, {"KI", "N"}, {"RW", "N"}, {"HO", "$03"}} {
		got, err := c.command(ctx, 0x4f, v.q, false)
		if err != nil {
			return err
		}
		if string(got) != v.w && !(v.q == "KI" && string(got) == "$00") {
			if v.q == "RW" || v.q == "HO" {
				return fmt.Errorf("%w: %s %q statt %q", ErrProfileMismatch, v.q, got, v.w)
			}
			return fmt.Errorf("%s: %q statt %q", v.q, got, v.w)
		}
	}
	// Never inherit a hardware TX permission from standalone or a previous process.
	if err := c.inhibit(ctx); err != nil {
		return fmt.Errorf("Start abgebrochen, XMITOK OFF nicht bestätigt: %w", err)
	}
	if err := c.ensureHPoll(ctx); err != nil {
		return fmt.Errorf("Initialisierung HPOLL: %w", err)
	}
	if err := c.initializeStation(ctx); err != nil {
		return fmt.Errorf("Initialisierung: %w", err)
	}
	profile := "HOST $03 · RAWHDLC OFF · HPOLL ON"
	monitor := "6"
	if s.cfg.Peer != "" || s.cfg.OpenBBS {
		if err := c.preparePeer(ctx); err != nil {
			return fmt.Errorf("AX.25-Test: %w", err)
		}
		profile += " · HBAUD 1200 · AX.25 v2 · MCON 6"
		if s.cfg.OpenBBS { profile += " · Offene BBS" } else { profile += " · Ziel " + s.cfg.Peer }
	} else {
		monitor, err = c.monitor(ctx)
		if err != nil {
			return fmt.Errorf("Packet-Monitor: %w", err)
		}
	}
	c.ready = true
	q := make(chan action, 16)
	done := make(chan struct{})
	s.mu.Lock()
	if s.requests != nil {
		s.mu.Unlock()
		return errors.New("session already running")
	}
	s.requests = q
	s.done = done
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.requests = nil
		close(done)
		s.mu.Unlock()
		s.emit(Event{Kind: "offline", Text: "Verbindung zum TNC beendet; Kanalzustände unbekannt"})
	}()
	s.emit(Event{Kind: "ready", Text: profile + " · MONITOR " + monitor})
	s.emit(Event{Kind: "tnc_mode", Text: c.mode})
	poll := time.NewTicker(s.cfg.Poll)
	defer poll.Stop()
	status := time.NewTicker(time.Second)
	defer status.Stop()
	channel := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-ev:
			if e.err != nil {
				return e.err
			}
			c.dispatch(e.b)
		case a := <-q:
			if err := a.ctx.Err(); err != nil {
				a.result <- err
				continue
			}
			err := c.perform(a.ctx, a)
			a.result <- err
			if c.release {
				return ErrReleased
			}
			if err != nil {
				var uncertain interface{ Uncertain() }
				if errors.As(err, &uncertain) {
					return err
				}
			}
		case <-poll.C:
			// A link message may be localized. Only a separate CO reply
			// establishes the actual channel and remote callsign.
			for i, pending := range c.refresh {
				if pending {
					c.refresh[i] = false
					if _, err := c.command(ctx, byte(0x40+i), "CO", false); err != nil {
						return err
					}
					break
				}
			}
			if _, err := c.command(ctx, 0x4f, "GG", true); err != nil {
				return err
			}
		case <-status.C:
			// Detect changes outside RadioDeck even on an otherwise quiet channel.
			xo, err := c.command(ctx, 0x4f, "XO", false)
			if err != nil {
				return fmt.Errorf("XMITOK nicht überprüfbar: %w", err)
			}
			if (c.mode == "rx" && string(xo) != "N") || (c.mode == "tx" && string(xo) != "Y") {
				if string(xo) == "Y" {
					if err := c.setXMIT(ctx, "N"); err != nil {
						return err
					}
				}
				return errors.New("XMITOK hat sich unerwartet geändert, Freigabe verworfen")
			}
			if _, err := c.command(ctx, byte(0x40+channel), "CO", false); err != nil {
				return err
			}
			channel = (channel + 1) % 10
		}
	}
}
func reader(ctx context.Context, p io.Reader, out chan<- incoming) {
	var d aea.Decoder
	var b [512]byte
	for {
		n, err := p.Read(b[:])
		for _, x := range b[:n] {
			v, e := d.Push(x)
			if v != nil || e != nil {
				select {
				case out <- incoming{v, e}:
				case <-ctx.Done():
					return
				}
			}
		}
		if err != nil {
			select {
			case out <- incoming{err: err}:
			case <-ctx.Done():
			}
			return
		}
		if n == 0 {
			select {
			case out <- incoming{err: io.ErrNoProgress}:
			case <-ctx.Done():
			}
			return
		}
	}
}
func (c *conn) write(ctx context.Context, b aea.Block) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wire, err := aea.EncodeHostBlock(b)
	if err != nil {
		return err
	}
	limit := time.Now().Add(c.s.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(limit) {
		limit = d
	}
	if err = c.p.SetWriteDeadline(limit); err != nil {
		return err
	}
	for len(wire) > 0 {
		n, e := c.p.Write(wire)
		if e != nil {
			return e
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		wire = wire[n:]
	}
	return nil
}
func (c *conn) dispatch(b *aea.Block) {
	if b == nil || !c.ready {
		return
	}
	switch {
	case b.Control == 0x5f:
		c.s.emit(Event{Kind: "error", Text: fmt.Sprintf("TNC-Status % X", b.Payload)})
	case b.Control == 0x3f:
		c.s.emit(Event{Kind: "monitor", Text: string(b.Payload)})
	case b.Control >= 0x30 && b.Control <= 0x39:
		c.s.emit(Event{Channel: int(b.Control - 0x30), Kind: "rx", Text: string(b.Payload)})
	case b.Control >= 0x50 && b.Control <= 0x59:
		c.refresh[b.Control-0x50] = true
		c.s.emit(Event{Channel: int(b.Control - 0x50), Kind: "link", Text: string(b.Payload)})
	case b.Control >= 0x40 && b.Control <= 0x49:
		if len(b.Payload) >= 7 && string(b.Payload[:2]) == "CO" {
			p := b.Payload[2:]
			if validStatus(p) {
				c.s.emit(Event{Channel: int(b.Control - 0x40), Kind: "status", Text: string(p), Outstanding: int(p[2] - 0x30)})
			}
		}
	}
}

type uncertain struct{ error }

func (uncertain) Uncertain() {}
func (c *conn) command(parent context.Context, ctl byte, command string, poll bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, c.s.cfg.Timeout)
	defer cancel()
	if err := c.write(ctx, aea.Block{Control: ctl, Payload: []byte(command)}); err != nil {
		return nil, uncertain{err}
	}
	for {
		select {
		case <-ctx.Done():
			return nil, uncertain{fmt.Errorf("%s: %w", command, ctx.Err())}
		case e := <-c.events:
			if e.err != nil {
				return nil, uncertain{e.err}
			}
			b := e.b
			if b == nil {
				continue
			}
			if ctl >= 0x40 && ctl <= 0x49 && command == "CO" && b.Control == ctl && len(b.Payload) >= 2 && string(b.Payload[:2]) == "CO" {
				if !validStatus(b.Payload[2:]) {
					return nil, uncertain{errors.New("ungültiger Kanalstatus")}
				}
				c.dispatch(b)
				return b.Payload[2:], nil
			}
			if b.Control == 0x4f && len(b.Payload) >= 2 && string(b.Payload[:2]) == command[:2] {
				if command == "CO" && ctl >= 0x40 && ctl <= 0x49 {
					return nil, uncertain{fmt.Errorf("Kanalstatus fehlt: %w", commandError(b.Payload[2:]))}
				}
				return b.Payload[2:], nil
			}
			c.dispatch(b)
			if poll && ((b.Control >= 0x30 && b.Control <= 0x39) || b.Control == 0x3f || (b.Control >= 0x40 && b.Control <= 0x49) || (b.Control >= 0x50 && b.Control <= 0x5f) || b.Control == 0x2f) {
				return nil, nil
			}
		}
	}
}
func (c *conn) perform(ctx context.Context, a action) error {
	if a.kind == "tnc-mode" {
		return c.switchMode(ctx, a.text)
	}
	if c.mode != "tx" {
		return errors.New("TNC ist nicht im TX ENABLE")
	}
	status, err := c.command(ctx, byte(0x40+a.channel), "CO", false)
	if err != nil {
		return err
	}
	state := int(status[0]-0x30) + 1
    mailbox := a.kind == "bbs-send"
    if mailbox {
        expected, reply, ok := strings.Cut(a.text, "\n")
        if !ok || !strings.EqualFold(strings.TrimSpace(string(status[5:])), expected) {
            return errors.New("mailbox peer changed")
        }
        a.kind, a.text = "send", reply
    }
    if peer := c.s.cfg.Peer; peer != "" {
		if a.kind == "connect" && a.text != peer {
			return fmt.Errorf("Nur direkte Verbindung zu %s erlaubt", peer)
		}
		if a.kind == "send" && !strings.EqualFold(strings.TrimSpace(string(status[5:])), peer) {
			return fmt.Errorf("Kanal gehört nicht zu %s", peer)
		}
	}
	switch a.kind {
	case "connect":
		if state != 1 {
			return errors.New("Kanal ist nicht frei")
		}
	case "send":
		if state < 5 {
			return errors.New("Kanal ist nicht verbunden")
		}
	case "disconnect":
		if state == 1 {
			return errors.New("Kanal ist bereits getrennt")
		}
	}
	switch a.kind {
	case "connect", "disconnect":
		cmd := "DI"
		if a.kind == "connect" {
			cmd = "CO" + a.text
		}
		reply, err := c.command(ctx, byte(0x40+a.channel), cmd, false)
		if err != nil {
			return err
		}
		if len(reply) != 1 || reply[0] != 0 {
			return commandError(reply)
		}
		if a.kind == "connect" {
			c.s.emit(Event{Channel: a.channel, Kind: "connecting", Text: "Verbindungsauftrag angenommen · " + a.text})
		} else {
			c.s.emit(Event{Channel: a.channel, Kind: "pending", Text: "Trennauftrag angenommen"})
		}
		// The command ACK is not evidence that the remote has answered.
		_, err = c.command(ctx, byte(0x40+a.channel), "CO", false)
		return err
	case "send":
		payload := []byte(a.text)
		if mailbox || c.s.cfg.Peer != "" || c.s.cfg.OpenBBS {
			payload = append(payload, '\r')
		}
		if err := c.write(ctx, aea.Block{Control: byte(0x20 + a.channel), Payload: payload}); err != nil {
			return uncertain{err}
		}
		deadline, cancel := context.WithTimeout(ctx, c.s.cfg.Timeout)
		defer cancel()
		for {
			if err := c.write(deadline, aea.Block{Control: 0x4f, Payload: []byte("GG")}); err != nil {
				return uncertain{err}
			}
			for {
				select {
				case <-deadline.Done():
					return uncertain{errors.New("Datenbestätigung fehlt; Ergebnis ungewiss")}
				case e := <-c.events:
					if e.err != nil {
						return uncertain{e.err}
					}
					b := e.b
					if b == nil {
						continue
					}
					if b.Control == 0x5f && string(b.Payload) == "XX\x00" {
						c.s.emit(Event{Channel: a.channel, Kind: "tx", Text: a.text})
						c.s.emit(Event{Channel: a.channel, Kind: "accepted", Text: "TNC hat Daten zur Übertragung angenommen; Zustellung noch nicht geprüft"})
						return nil
					}
					if b.Control == 0x5f {
						return uncertain{fmt.Errorf("TNC Status: %x", b.Payload)}
					}
					c.dispatch(b)
					if b.Control == 0x4f && string(b.Payload) == "GG\x00" {
						goto next
					}
					if (b.Control >= 0x30 && b.Control <= 0x59) || b.Control == 0x2f {
						goto next
					}
				}
			}
		next:
			select {
			case <-deadline.Done():
				return uncertain{deadline.Err()}
			case <-time.After(c.s.cfg.Poll):
			}
		}
	}
	return errors.New("ungültige Aktion")
}

func (c *conn) setXMIT(ctx context.Context, want string) error {
	ack, err := c.command(ctx, 0x4f, "XO"+want, false)
	if err != nil {
		return uncertain{fmt.Errorf("XMITOK Änderung ungewiss: %w", err)}
	}
	if len(ack) != 1 || ack[0] != 0 {
		return uncertain{fmt.Errorf("XMITOK Antwort unerwartet: %x", ack)}
	}
	got, err := c.command(ctx, 0x4f, "XO", false)
	if err != nil {
		return uncertain{fmt.Errorf("XMITOK Rücklesung ungewiss: %w", err)}
	}
	if string(got) != want {
		return uncertain{fmt.Errorf("XMITOK Rücklesung %q statt %q", got, want)}
	}
	return nil
}

var ErrProfileMismatch = errors.New("TNC-Profil muss zu HOST $03 / RAWHDLC OFF wechseln")
var ErrConfirmationRequired = errors.New("Aktive Verbindungen oder unbestätigte Pakete: Bestätigung erforderlich")
var ErrReleased = errors.New("Schnittstelle für Standalone freigegeben")

func commandError(reply []byte) error {
	if len(reply) != 1 {
		return fmt.Errorf("Unerwartete TNC-Antwort: % X", reply)
	}
	names := map[byte]string{1: "Ungültiger Parameter", 2: "Zu viele Parameter", 3: "Parameter fehlt", 4: "Parameter zu lang", 5: "Wert außerhalb des Bereichs", 6: "Ungültiges Rufzeichen", 7: "Unbekannter Befehl", 8: "Ungültiger VIA-Pfad", 9: "Während Verbindung nicht erlaubt", 10: "MYCALL fehlt", 11: "MYSELCAL fehlt", 12: "Bereits verbunden", 13: "Nicht verbunden", 14: "Abweichende Verbindungen", 15: "Zu viele unbestätigte Pakete", 16: "Uhr nicht gestellt", 17: "ALL/NONE/YES/NO erwartet", 21: "In diesem Modus nicht erlaubt"}
	if name, ok := names[reply[0]]; ok {
		return fmt.Errorf("TNC $%02X: %s", reply[0], name)
	}
	return fmt.Errorf("TNC-Fehler $%02X", reply[0])
}
func (c *conn) idle(ctx context.Context) (bool, error) {
	for ch := 0; ch < 10; ch++ {
		v, e := c.command(ctx, byte(0x40+ch), "CO", false)
		if e != nil {
			return false, e
		}
		if v[0] != '0' || v[2] != '0' || v[4] != '0' {
			return false, nil
		}
	}
	return true, nil
}
func (c *conn) initializeStation(ctx context.Context) error {
	call := strings.ToUpper(strings.TrimSpace(c.s.cfg.MYCALL))
	if !callsign.MatchString(call) {
		return errors.New("Ungültiges MYCALL")
	}
	current, err := c.command(ctx, 0x4f, "ML", false)
	if err != nil {
		return err
	}
	needCall := !strings.EqualFold(strings.TrimSpace(string(current)), call)
	if needCall {
		idle, e := c.idle(ctx)
		if e != nil {
			return e
		}
		if !idle {
			return errors.New("Aktive Verbindung verhindert Initialisierung")
		}
	}
	if needCall {
		ack, e := c.command(ctx, 0x4f, "ML"+call, false)
		if e != nil {
			return e
		}
		if len(ack) != 1 || ack[0] != 0 {
			return commandError(ack)
		}
		read, e := c.command(ctx, 0x4f, "ML", false)
		if e != nil {
			return e
		}
		if !strings.EqualFold(strings.TrimSpace(string(read)), call) {
			return errors.New("MYCALL Rücklesung fehlgeschlagen")
		}
	}
	c.mode = "rx"
	return nil
}
func (c *conn) switchMode(ctx context.Context, value string) error {
	pieces := strings.Split(value, ":")
	mode := pieces[0]
	confirmed := len(pieces) == 2 && pieces[1] == "confirm"
	if mode != "rx" && mode != "tx" && mode != "standalone" {
		return errors.New("Ungültiger TNC-Modus")
	}
	if mode == "standalone" && (c.s.cfg.Peer != "" || c.s.cfg.OpenBBS) {
		return errors.New("Kein Standalone im AX.25-Test")
	}
	if mode == "rx" {
		// DISARM must never wait for an idle link or for a confirmation.
		if err := c.inhibit(ctx); err != nil {
			return uncertain{err}
		}
		if c.s.cfg.Peer != "" || c.s.cfg.OpenBBS {
			if err := c.setting(ctx, "CF", "NONE", c.allowedCalls()); err != nil {
				return uncertain{fmt.Errorf("XMITOK OFF bestätigt, CFROM unklar: %w", err)}
			}
		}
	} else {
		if !c.s.cfg.AllowTX {
			return errors.New("TX gesperrt")
		}
		if !confirmed || (mode == "standalone" && c.mode != "tx") {
			return ErrConfirmationRequired
		}
		if mode == "tx" && c.mode != "rx" {
			return errors.New("ARM nur aus bestätigtem RX möglich")
		}
		idle, err := c.idle(ctx)
		if err != nil {
			return err
		}
		if !idle {
			return errors.New("Kanal belegt, CONPERM aktiv oder Pakete ausstehend")
		}
		xo, err := c.command(ctx, 0x4f, "XO", false)
		if err != nil {
			return err
		}
		if mode == "tx" {
			if err := c.requireOff(ctx, xo); err != nil {
				return fmt.Errorf("ARM abgebrochen: %w", err)
			}
			if c.s.cfg.Peer != "" || c.s.cfg.OpenBBS {
				if err := c.allowPeer(ctx); err != nil {
					return fmt.Errorf("ARM abgebrochen: %w", err)
				}
			}
			if err := c.setXMIT(ctx, "Y"); err != nil {
				return err
			}
		} else if string(xo) != "Y" {
			return uncertain{errors.New("Standalone abgebrochen: XMITOK ON nicht bestätigt")}
		}
	}
	c.mode = mode
	c.s.emit(Event{Kind: "tnc_mode", Text: mode})
	if mode == "standalone" {
		c.release = true
	}
	return nil
}

// An unexpected ON invalidates the operator's confirmation even if the
// transmitter can immediately be inhibited again.
func (c *conn) requireOff(ctx context.Context, xo []byte) error {
	if string(xo) == "N" {
		return nil
	}
	if string(xo) == "Y" {
		if err := c.setXMIT(ctx, "N"); err != nil {
			return err
		}
	}
	return uncertain{errors.New("XMITOK OFF nicht durchgehend bestätigt")}
}

func (c *conn) ensureHPoll(ctx context.Context) error {
	v, e := c.command(ctx, 0x4f, "HP", false)
	if e != nil {
		return e
	}
	if string(v) == "Y" {
		return nil
	}
	if string(v) != "N" {
		return fmt.Errorf("unbekannter HPOLL-Wert %q", v)
	}
	ack, e := c.command(ctx, 0x4f, "HPY", false)
	if e != nil {
		return e
	}
	if len(ack) != 1 || ack[0] != 0 {
		return commandError(ack)
	}
	v, e = c.command(ctx, 0x4f, "HP", false)
	if e != nil {
		return e
	}
	if string(v) != "Y" {
		return errors.New("HPOLL-Rücklesung fehlgeschlagen")
	}
	return nil
}

func validStatus(v []byte) bool {
	if len(v) < 5 {
		return false
	}
	for _, b := range v[:5] {
		if b < 0x30 || b > 0x3f {
			return false
		}
	}
	return v[1] <= '1' && v[4] <= '1'
}

func (c *conn) inhibit(ctx context.Context) error {
	xo, err := c.command(ctx, 0x4f, "XO", false)
	if err != nil {
		return err
	}
	switch string(xo) {
	case "N":
		return nil
	case "Y":
		return c.setXMIT(ctx, "N")
	default:
		return errors.New("XMITOK unbekannt")
	}
}

// Preserve any active monitor level. Only enable a disabled monitor, after
// XMITOK OFF has been read back. Do not change connected-mode filtering.
func (c *conn) monitor(ctx context.Context) (string, error) {
	v, err := c.command(ctx, 0x4f, "MN", false)
	if err != nil {
		return "", err
	}
	if string(v) == "0" {
		ack, err := c.command(ctx, 0x4f, "MN4", false)
		if err != nil {
			return "", err
		}
		if len(ack) != 1 || ack[0] != 0 {
			return "", commandError(ack)
		}
		v, err = c.command(ctx, 0x4f, "MN", false)
		if err != nil {
			return "", err
		}
		if string(v) != "4" {
			return "", fmt.Errorf("MONITOR 4 nicht bestätigt: %q", v)
		}
	}
	if len(v) != 1 || v[0] < '1' || v[0] > '6' {
		return "", fmt.Errorf("MONITOR ungültig: %q", v)
	}
	return string(v), nil
}
