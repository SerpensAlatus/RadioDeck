package network

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// LinBPQ is a client of the local transparent FBBPORT, not a Telnet terminal.
// Neither credentials nor arbitrary command strings are exposed to HTTP.
type LinBPQ struct {
	address, user, password string
	dial                    func(context.Context, string, string) (net.Conn, error)
}

func NewLinBPQ(address, user, password string) (*LinBPQ, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		return nil, errors.New("LinBPQ benötigt eine Loopback-IP mit FBBPORT")
	}
	for _, s := range []string{user, password} {
		if len(s) == 0 || len(s) > 64 || strings.ContainsAny(s, "\x00\r\n,") {
			return nil, errors.New("Ungültige LinBPQ-Zugangsdaten")
		}
	}
	d := &net.Dialer{Timeout: 4 * time.Second}
	return &LinBPQ{address: address, user: user, password: password, dial: d.DialContext}, nil
}

type stream struct {
	net.Conn
	reader *bufio.Reader
	prefix string
	stop   func() bool
}

func (s *stream) close() {
	s.stop()
	s.Conn.Close()
}

func (s *stream) line() (string, error) {
	b, err := s.reader.ReadSlice('\r')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func (b *LinBPQ) login(ctx context.Context) (*stream, error) {
	conn, err := b.dial(ctx, "tcp", b.address)
	if err != nil {
		return nil, errors.New("LinBPQ-FBBPORT nicht erreichbar")
	}
	s := &stream{Conn: conn, reader: bufio.NewReaderSize(conn, 8192)}
	s.stop = context.AfterFunc(ctx, func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	_, err = io.WriteString(conn, b.user+"\r"+b.password+"\rVERSION\r")
	for i := 0; err == nil && i < 32; i++ {
		var line string
		line, err = s.line()
		if prefix, _, ok := strings.Cut(line, "} Version "); ok && prefix != "" && len(prefix) <= 20 {
			s.prefix = prefix + "} "
			return s, nil
		}
	}
	s.close()
	return nil, errors.New("LinBPQ-Anmeldung oder VERSION fehlgeschlagen")
}

// VERSION marks the end of multi-line responses, even for an empty table.
// A quiet TCP interval alone cannot delimit a response.
func (s *stream) query(command, heading string) ([]string, error) {
	if _, err := io.WriteString(s, command+"\rVERSION\r"); err != nil {
		return nil, err
	}
	header, err := s.line()
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(header, s.prefix+heading) {
		return nil, fmt.Errorf("LinBPQ hat %s nicht bestätigt", command)
	}
	lines := []string{strings.TrimPrefix(header, s.prefix)}
	for size := 0; size < 128*1024; {
		line, err := s.line()
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(line, s.prefix+"Version ") {
			return lines, nil
		}
		if line != "" {
			lines = append(lines, line)
		}
		size += len(line) + 1
	}
	return nil, errors.New("LinBPQ-Tabelle zu groß")
}

func (b *LinBPQ) Tables(ctx context.Context) (Tables, error) {
	s, err := b.login(ctx)
	if err != nil {
		return Tables{}, err
	}
	defer s.close()
	t := Tables{Local: strings.TrimSuffix(s.prefix, "} ")}
	for _, q := range []struct {
		cmd, heading string
		dst          *[]string
	}{
		{"PORTS", "Ports", &t.Ports}, {"NODES", "Nodes", &t.Nodes},
		{"ROUTES", "Routes", &t.Routes}, {"LINKS", "Links", &t.Links},
		{"USERS", "G8BPQ", &t.Users},
	} {
		lines, err := s.query(q.cmd, q.heading)
		if err != nil {
			return Tables{}, err
		}
		*q.dst = lines[1:]
	}
	return t, nil
}

func matchesMapping(lines []string, n Node) bool {
	matches := 0
	base, _, _ := strings.Cut(n.Call, "-")
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != n.Call && f[0] != base && f[0] != n.Call+"-0") {
			continue
		}
		if len(f) < 6 || f[1] != "=" || f[4] != "=" || !strings.EqualFold(f[2], n.Host) || f[3] != strconv.Itoa(n.UDP) {
			return false
		}
		matches++
	}
	return matches == 1
}

func destination(label string) string {
	_, call, ok := strings.Cut(label, ":")
	if ok {
		return call
	}
	return label
}

func (s *stream) connectCommand(n Node) (string, error) {
	switch n.Kind {
	case "axip", "axudp":
		lines, err := s.query(fmt.Sprintf("AXRESOLVER %d", n.Port), fmt.Sprintf("AXIP Resolver info for Port %d", n.Port))
		if err != nil {
			return "", err
		}
		if !matchesMapping(lines[1:], n) {
			return "", errors.New("AXIP-MAP fehlt oder weicht ab. LinBPQ-Konfiguration prüfen")
		}
	case "radio":
		lines, err := s.query("PORTS", "Ports")
		if err != nil {
			return "", err
		}
		for _, line := range lines[1:] {
			if f := strings.Fields(line); len(f) > 0 && f[0] == strconv.Itoa(n.Port) {
				return fmt.Sprintf("C %d !%s", n.Port, n.Call), nil
			}
		}
		return "", errors.New("Funkport in LinBPQ nicht vorhanden")
	case "netrom":
		lines, err := s.query("NODES "+n.Call, "Routes to: ")
		if err != nil || len(lines) < 2 || destination(strings.TrimPrefix(lines[0], "Routes to: ")) != n.Call {
			return "", errors.New("Keine NET/ROM-Route zum Ziel")
		}
		return "C " + n.Call, nil
	default:
		return "", errors.New("Unbekannter Pfad")
	}
	// Explicit port and ! prevent an implicit switch to a NET/ROM RF route.
	return fmt.Sprintf("C %d !%s", n.Port, n.Call), nil
}

func (b *LinBPQ) Run(ctx context.Context, n Node, up func()) error {
	if err := n.validate(); err != nil {
		return err
	}
	s, err := b.login(ctx)
	if err != nil {
		return err
	}
	defer s.close()
	cmd, err := s.connectCommand(n)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.SetDeadline(time.Now().Add(120 * time.Second))
	if _, err = io.WriteString(s, cmd+"\r"); err != nil {
		return err
	}
	for {
		line, err := s.line()
		if err != nil {
			return errors.New("Verbindung nicht bestätigt")
		}
		if !strings.HasPrefix(line, s.prefix) {
			continue
		}
		msg := strings.TrimPrefix(line, s.prefix)
		if strings.HasPrefix(msg, "Trying ") || strings.HasPrefix(msg, "Connecting ") {
			continue
		}
		called, ok := strings.CutPrefix(msg, "Connected to ")
		if !ok || destination(called) != n.Call {
			return errors.New("LinBPQ konnte das Ziel nicht verbinden")
		}
		break
	}
	s.SetDeadline(time.Time{})
	up()
	// FBBPORT may retain the TCP session when the radio/link is gone.
	// Observe the local disconnect indication, never interpret remote commands.
	for {
		line, err := s.line()
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return errors.New("LinBPQ-Sitzung beendet")
		}
		if line == "Disconnected from Node - Telnet Session kept" || strings.HasPrefix(line, s.prefix+"Disconnected from ") {
			return errors.New("Gegenstelle getrennt")
		}
	}
}
