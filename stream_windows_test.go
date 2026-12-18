package main

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestNativeCaptureGateCancellation(t *testing.T) {
	captureSlot <- struct{}{}
	defer func() { <-captureSlot }()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err := capture(ctx, "invalid"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("waiting capture did not cancel", err)
	}
}

// PrintWindow sends messages to the source thread. Pump these while a
// separate worker observes a dedicated, non-activating test window.
func TestNativeStream(t *testing.T) {
	for _, change := range []string{"hide", "rename"} {
		t.Run(change, func(t *testing.T) { testStreamLoss(t, change) })
	}
}

func testStreamLoss(t *testing.T, change string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initDesktop()
	cls, _ := syscall.UTF16PtrFromString("STATIC")
	title, _ := syscall.UTF16PtrFromString("OpenDive stream sample")
	h, _, err := winUI.NewProc("CreateWindowExW").Call(0x8000080, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), 0x10cf0000, 32, 32, 375, 180, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	winUI.NewProc("UpdateWindow").Call(h)
	target, e := inspectWindow(h)
	if e != nil {
		t.Fatal(e)
	}
	var s windowStream
	defer s.Stop()
	fx := effects{capture: capture, windows: func() ([]Window, error) { return []Window{target.Window}, nil }}
	if e = s.Start(t.Context(), fx, target.ID, 5); e != nil {
		t.Fatal(e)
	}
	peek := winUI.NewProc("PeekMessageW")
	dispatch := winUI.NewProc("DispatchMessageW")
	var msg [8]uintptr
	deadline := time.Now().Add(7 * time.Second)
	var first int64
	changed := false
	for time.Now().Before(deadline) {
		for i := 0; i < 50; i++ {
			ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg[0])), h, 0, 0, 1)
			if ok == 0 {
				break
			}
			dispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
		}
		info, data := s.Latest(0)
		if !info.Active {
			if !changed || info.Error == "" || data != nil {
				t.Fatal("unexpected stream termination", info)
			}
			return
		}
		if len(data) > 0 && !changed {
			if first == 0 {
				first = info.Captured
			}
			if info.Captured > first {
				if change == "rename" {
					newTitle, _ := syscall.UTF16PtrFromString("New document")
					winUI.NewProc("SetWindowTextW").Call(h, uintptr(unsafe.Pointer(newTitle)))
				} else {
					winUI.NewProc("ShowWindow").Call(h, 0)
				}
				changed = true
			}
		}
		time.Sleep(3 * time.Millisecond)
	}
	t.Fatal("no capture progress", s.Status())
}
