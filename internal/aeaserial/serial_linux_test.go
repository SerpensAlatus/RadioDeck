//go:build linux && !android

package aeaserial

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestApplyLineSettings(t *testing.T) {
	settings := unix.Termios{
		Iflag: unix.IXON | unix.IXOFF | unix.ICRNL,
		Oflag: unix.OPOST,
		Cflag: unix.CS7 | unix.PARENB | unix.CSTOPB,
		Lflag: unix.ICANON | unix.ECHO,
	}
	applyLineSettings(&settings, speeds[9600], false)
	wantCflag := uint32(unix.B9600 | unix.CS8 | unix.CREAD | unix.CLOCAL | unix.CRTSCTS)
	if settings.Cflag != wantCflag || settings.Ispeed != unix.B9600 || settings.Ospeed != unix.B9600 {
		t.Fatalf("wrong speed or 8N1 RTS/CTS flags: %+v", settings)
	}
	if settings.Iflag != 0 || settings.Oflag != 0 || settings.Lflag != 0 {
		t.Fatalf("non-binary line behavior: %+v", settings)
	}
	if settings.Cc[unix.VMIN] != 1 || settings.Cc[unix.VTIME] != 0 {
		t.Fatalf("unexpected read thresholds: %+v", settings.Cc)
	}
	applyLineSettings(&settings, speeds[9600], true)
	if settings.Cflag != wantCflag&^unix.CRTSCTS {
		t.Fatalf("fixed RTS profile must disable RTS/CTS: %+v", settings)
	}
}
