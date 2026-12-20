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
	// Give PrintWindow contrasting pixels even before the caption is painted.
	const visibleBlackRect = 0x50000004 // WS_CHILD | WS_VISIBLE | SS_BLACKRECT
	child, _, err := winUI.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(cls)), 0, visibleBlackRect, 12, 12, 80, 40, h, 0, 0, 0)
	if child == 0 {
		t.Fatal(err)
	}
	const redraw = 0x0585 // RDW_FRAME | RDW_UPDATENOW | RDW_ALLCHILDREN | RDW_ERASE | RDW_INVALIDATE
	if ok, _, err := winUI.NewProc("RedrawWindow").Call(h, 0, 0, redraw); ok == 0 {
		t.Fatal(err)
	}
	target, e := inspectWindow(h)
	if e != nil {
		t.Fatal(e)
	}
	peek := winUI.NewProc("PeekMessageW")
	dispatch := winUI.NewProc("DispatchMessageW")
	var msg [8]uintptr
	pump := func() {
		for i := 0; i < 50; i++ {
			ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg[0])), h, 0, 0, 1)
			if ok == 0 {
				break
			}
			dispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
		}
	}
	// A visible HWND can still yield a blank frame on a newly started desktop.
	// Wait only during fixture setup. Every live capture must succeed until
	// the deliberate hide or rename, including the first worker capture.
	readyBy := time.Now().Add(2 * time.Second)
	for {
		pump()
		if _, err := renderWindow(t.Context(), target.ID); err == nil {
			break
		} else if time.Now().After(readyBy) {
			t.Fatalf("test window never became capturable: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var s windowStream
	defer s.Stop()
	fx := effects{capture: capture, windows: func() ([]Window, error) { return []Window{target.Window}, nil }}
	if e = s.Start(t.Context(), fx, target.ID, 5); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(7 * time.Second)
	var first int64
	changed := false
	for time.Now().Before(deadline) {
		pump()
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
