// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

//go:build !linux || android

package aeaserial

import (
	"context"
	"errors"

	"radiodeck/internal/aea"
)

func Supported() bool        { return false }
func SupportedBaud(int) bool { return false }

func Open(ctx context.Context, path string, baud int) (aea.Port, error) {
	return OpenWithLineMode(ctx, path, baud, false)
}

func OpenWithLineMode(context.Context, string, int, bool) (aea.Port, error) {
	return nil, errors.New("aea serial: physical ports require Linux")
}
