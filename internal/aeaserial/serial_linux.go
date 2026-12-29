// Modified for RadioDeck on 2026-12-29. See NOTICE.md for source and changes.

//go:build linux && !android

// Package aeaserial opens a physical RS-232 transport for the AEA session.
package aeaserial

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"radiodeck/internal/aea"
)

var speeds = map[int]uint32{
	300: unix.B300, 600: unix.B600, 1200: unix.B1200, 2400: unix.B2400,
	4800: unix.B4800, 9600: unix.B9600, 19200: unix.B19200,
}

func SupportedBaud(baud int) bool {
	_, ok := speeds[baud]
	return ok
}

func Supported() bool { return true }

// Open uses the RTS/CTS profile from AEA §4.1.3.
func Open(ctx context.Context, path string, baud int) (aea.Port, error) {
	return OpenWithLineMode(ctx, path, baud, false)
}

// OpenWithLineMode selects fixed RTS/DTR for receive-only bench work
// when assertRTS is true.
func OpenWithLineMode(ctx context.Context, path string, baud int, assertRTS bool) (aea.Port, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	speed, ok := speeds[baud]
	if !ok {
		return nil, fmt.Errorf("aea serial: unsupported baud %d", baud)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return nil, fmt.Errorf("aea serial: not a character device")
	}
	if err := checkOwners("/proc", info, -1); err != nil {
		return nil, err
	}
	port, err := os.OpenFile(path, os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	raw, err := port.SyscallConn()
	if err == nil {
		var configureErr error
		err = raw.Control(func(fd uintptr) {
			if configureErr = unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB); configureErr != nil {
				return
			}
			if configureErr = unix.IoctlSetInt(int(fd), unix.TIOCEXCL, 0); configureErr != nil {
				return
			}
			if configureErr = checkOwners("/proc", info, int(fd)); configureErr != nil {
				_ = unix.IoctlSetInt(int(fd), unix.TIOCNXCL, 0)
				return
			}
			configureErr = configure(int(fd), speed, assertRTS)
		})
		if err == nil {
			err = configureErr
		}
	}
	if err == nil {
		err = port.SetWriteDeadline(time.Time{})
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		port.Close()
		return nil, fmt.Errorf("aea serial: configure %s: %w", path, err)
	}
	return port, nil
}

func configure(fd int, speed uint32, assertRTS bool) error {
	settings, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	applyLineSettings(settings, speed, assertRTS)
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, settings); err != nil {
		return err
	}
	lines := unix.TIOCM_DTR
	if assertRTS {
		lines |= unix.TIOCM_RTS
	}
	return unix.IoctlSetPointerInt(fd, unix.TIOCMBIS, lines)
}

func applyLineSettings(settings *unix.Termios, speed uint32, assertRTS bool) {
	settings.Iflag = 0
	settings.Oflag = 0
	settings.Lflag = 0
	settings.Cflag = speed | unix.CS8 | unix.CREAD | unix.CLOCAL
	if !assertRTS {
		settings.Cflag |= unix.CRTSCTS
	}
	settings.Ispeed = speed
	settings.Ospeed = speed
	settings.Cc[unix.VMIN] = 1
	settings.Cc[unix.VTIME] = 0
}

// checkOwners refuses uncertain ownership. The second scan runs after TIOCEXCL;
// privileged processes can still bypass it, so administrative isolation is required.
func checkOwners(root string, device os.FileInfo, ownFD int) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("aea serial: cannot inspect owners: %w", err)
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name(), "fd")
		fds, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("aea serial: cannot inspect process %d: %w", pid, err)
		}
		for _, fd := range fds {
			n, err := strconv.Atoi(fd.Name())
			if err != nil {
				continue
			}
			if root == "/proc" && pid == os.Getpid() && n == ownFD {
				continue
			}
			fi, err := os.Stat(filepath.Join(dir, fd.Name()))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("aea serial: cannot inspect fd %d/%d: %w", pid, n, err)
			}
			if sameDevice(device, fi) {
				return fmt.Errorf("aea serial: port already open by process %d", pid)
			}
		}
	}
	return nil
}

func sameDevice(a, b os.FileInfo) bool {
	if os.SameFile(a, b) {
		return true
	}
	if a.Mode()&os.ModeCharDevice == 0 || b.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	x, xok := a.Sys().(*syscall.Stat_t)
	y, yok := b.Sys().(*syscall.Stat_t)
	return xok && yok && x.Rdev == y.Rdev
}
