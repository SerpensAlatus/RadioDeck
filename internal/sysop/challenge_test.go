package sysop

import (
	"crypto/ed25519"
	"testing"
	"time"
)

func TestChallenge(t *testing.T) {
	key, secret, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	create := func() *Challenge {
		c, err := New(key, "N0LAB", "TEST-1", "stream-2", "status")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := create()
	signature := ed25519.Sign(secret, []byte(c.Message()))
	if !c.Verify(signature) || c.Verify(signature) || create().Verify(signature) {
		t.Fatal("session or replay check")
	}
	c = create()
	sig := ed25519.Sign(secret, []byte(c.Message()))
	c.expires = time.Now().Add(-time.Second)
	if c.Verify(sig) {
		t.Fatal("expired challenge")
	}
	if _, err := New(key, "N0LAB", "TEST", "1", "send"); err == nil {
		t.Fatal("write operation allowed")
	}
	if _, err := New(nil, "N0LAB", "TEST", "1", "routes"); err == nil {
		t.Fatal("missing trusted key")
	}
}
