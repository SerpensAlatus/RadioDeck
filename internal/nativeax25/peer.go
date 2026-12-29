package nativeax25

import (
	"context"
	"errors"
	"fmt"
	"strings"
 "time"
)

// A non-zero SSID matters here. CFROM YES with a bare callsign may accept
// every SSID of the station. A test peer must identify one endpoint.
func ValidatePeer(local, peer string) error {
	if !callsign.MatchString(local) || !callsign.MatchString(peer) || peer == local ||
		!strings.Contains(peer, "-") || strings.HasSuffix(peer, "-0") {
		return errors.New("AX.25-Test benötigt eine andere Gegenstation mit SSID 1–15")
	}
	return nil
}

// Program only known values with the transmitter inhibited. Read the actual
// setting back rather than inferring success from a command acknowledgement.
func (c *conn) setting(ctx context.Context, key, want string, replace ...string) error {
	read := func() (string, error) {
		reply, err := c.command(ctx, 0x4f, key, false)
		return strings.ToUpper(strings.Join(strings.Fields(string(reply)), " ")), err
	}
	got, err := read()
	if err != nil || got == want {
		return err
	}
	for _, old := range replace {
		if got != old {
			continue
		}
		ack, err := c.command(ctx, 0x4f, key+want, false)
		if err != nil {
			return err
		}
		if len(ack) != 1 || ack[0] != 0 {
			return fmt.Errorf("%s: %w", key, commandError(ack))
		}
		got, err = read()
		if err != nil || got == want {
			return err
		}
		break
	}
	return fmt.Errorf("%s: erwartet %q, gelesen %q", key, want, got)
}

func (c *conn) allowedCalls() string {
 if c.s.cfg.OpenBBS { return "ALL" }
 return "YES "+c.s.cfg.Peer
}

func (c *conn) preparePeer(ctx context.Context) error {
	idle, err := c.idle(ctx)
	if err != nil {
		return err
	}
	waiting := false
 for !idle {
        if !c.s.cfg.OpenBBS { return errors.New("AX.25-Test erfordert zehn freie Kanäle ohne CONPERM") }
        if !waiting {
            c.s.emit(Event{Kind:"waiting", Text:"Warte auf freie AX.25-Kanäle (automatische Prüfung; RX)"})
            waiting = true
        }
        select { case <-ctx.Done(): return ctx.Err(); case <-time.After(time.Second): }
        if err := c.setting(ctx,"XO","N"); err != nil { return err }
        idle, err = c.idle(ctx)
        if err != nil { return err }
    }
	// The separate RX preparation disables beacons and digipeating. Refuse
	// to overwrite custom station lists. MailDrop content is never accessed.
	for _, check := range []struct{ key, value string }{
		{"XO", "N"}, {"BE", "E 0"}, {"HI", "N"}, {"RL", "N"}, {"DF", "NONE"},
	} {
		if err := c.setting(ctx, check.key, check.value); err != nil {
			return err
		}
	}
	if c.s.cfg.OpenBBS {
        // Explicit open mode may replace a previous test callsign filter.
        reply, err := c.command(ctx, 0x4f, "CF", false)
        if err != nil { return err }
        old := strings.ToUpper(strings.Join(strings.Fields(string(reply)), " "))
        if err := c.setting(ctx, "CF", "NONE", old); err != nil { return err }
    } else if err := c.setting(ctx, "CF", "NONE", c.allowedCalls()); err != nil {
        return err
    }
	for _, setting := range []struct {
		key, value string
		previous   []string
	}{
		{"HB", "1200", []string{"45", "50", "57", "75", "100", "110", "150", "200", "300", "400", "600", "2400", "4800", "9600"}},
		{"AV", "Y", []string{"N"}},
		{"CM", "N", []string{"Y"}},
		{"MV", "N", []string{"Y"}},
		{"MN", "6", []string{"0", "1", "2", "3", "4", "5"}},
		{"MC", "6", []string{"0", "1", "2", "3", "4", "5"}},
	} {
		if err := c.setting(ctx, setting.key, setting.value, setting.previous...); err != nil {
			return err
		}
	}
	return c.setting(ctx, "XO", "N")
}

// Called only after explicit ARM, before XMITOK ON. Open BBS uses ALL;
// the optional test mode retains its explicit callsign filter.
func (c *conn) allowPeer(ctx context.Context) error {
	for _, check := range []struct{ key, value string }{
		{"HB", "1200"}, {"AV", "Y"}, {"ML", c.s.cfg.MYCALL}, {"BE", "E 0"},
		{"HI", "N"}, {"RL", "N"}, {"DF", "NONE"}, {"CM", "N"}, {"MV", "N"},
	} {
		if err := c.setting(ctx, check.key, check.value); err != nil {
			return err
		}
	}
	if err := c.setting(ctx, "CF", c.allowedCalls(), "NONE"); err != nil {
		return err
	}
	xo, err := c.command(ctx, 0x4f, "XO", false)
	if err != nil {
		return err
	}
	return c.requireOff(ctx, xo)
}
