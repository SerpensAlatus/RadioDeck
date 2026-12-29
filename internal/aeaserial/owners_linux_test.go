//go:build linux && !android

package aeaserial

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOwnerScan(t *testing.T) {
	root := t.TempDir()
	device := filepath.Join(root, "tty")
	if err := os.WriteFile(device, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(device)
	dir := filepath.Join(root, "123", "fd")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkOwners(root, info, -1); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(device, filepath.Join(dir, "4")); err != nil {
		t.Fatal(err)
	}
	if err := checkOwners(root, info, -1); err == nil {
		t.Fatal("existing owner missed")
	}
}
