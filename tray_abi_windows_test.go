package main

import (
	"testing"
	"unsafe"
)

func TestTrayABI(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(trayIcon{}) != 976 {
		t.Fatalf("invalid NOTIFYICONDATAW size %d", unsafe.Sizeof(trayIcon{}))
	}
}
