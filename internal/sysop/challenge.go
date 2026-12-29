// Package sysop prepares signed read-only requests for future RF sessions.
// It has no transport, key enrollment, command interpreter or active listener.
package sysop

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// Challenge belongs to one authenticated operation on one AX.25 link.
// The receiver must retain it only in that session and discard it on unlink.
type Challenge struct {
	key     ed25519.PublicKey
	message string
	expires time.Time
	used    atomic.Bool
}

// New requires an operator key from a local trust store, never from the wire.
// Only the two read-only requests below have a defined signing format.
func New(key ed25519.PublicKey, station, peer, session, operation string) (*Challenge, error) {
	if len(key) != ed25519.PublicKeySize || (operation != "status" && operation != "routes") {
		return nil, errors.New("SYSOP nicht freigegeben")
	}
	for _, s := range []string{station, peer, session} {
		if len(s) < 1 || len(s) > 40 || strings.ContainsAny(s, " \x00\r\n") {
			return nil, errors.New("Ungültige SYSOP-Sitzung")
		}
	}
	return &Challenge{
		key:     bytes.Clone(key),
		message: fmt.Sprintf("RadioDeck-SYSOP/1 %s %s %s %s %s", station, peer, session, operation, rand.Text()),
		expires: time.Now().Add(90 * time.Second),
	}, nil
}

func (c *Challenge) Message() string { return c.message }

// Verify consumes the challenge even on failure. No privileges are retained.
func (c *Challenge) Verify(signature []byte) bool {
	return c != nil && !c.used.Swap(true) && time.Now().Before(c.expires) &&
		ed25519.Verify(c.key, []byte(c.message), signature)
}
