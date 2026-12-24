package main

import (
	"context"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Run on an interactive Windows desktop with an English OCR language pack.
// Exercise real Win32 children, the bounded UIA worker and isolated PrintWindow
// worker without enumerating any of the tester's windows.
func TestNativeReadPilot(t *testing.T) {
	if os.Getenv("OPENDIVE_NATIVE_READ") != "1" {
		t.Skip("interactive Windows desktop required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initDesktop()
	makeWindow := func(parent uintptr, class, title string, style uintptr, x, y, w, height int) uintptr {
		cls, _ := syscall.UTF16PtrFromString(class)
		label, _ := syscall.UTF16PtrFromString(title)
		h, _, err := winUI.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(label)), style, uintptr(x), uintptr(y), uintptr(w), uintptr(height), parent, 0, 0, 0)
		if h == 0 {
			t.Fatal(err)
		}
		return h
	}
	h := makeWindow(0, "STATIC", "Local read fixture", 0x10cf0000, 40, 40, 700, 400)
	defer winUI.NewProc("DestroyWindow").Call(h)
	button := makeWindow(h, "BUTTON", "Save", 0x50000000, 50, 60, 160, 50)
	makeWindow(h, "STATIC", "Export complete", 0x50000000, 100, 160, 350, 60)
	target, err := inspectWindow(h)
	if err != nil {
		t.Fatal(err)
	}
	src := readSource{Window: target.Window, Handle: h}
	check := func(ocr bool, mask []int, want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		type result struct {
			o observation
			e error
		}
		ch := make(chan result, 1)
		go func() {
			var o observation
			var e error
			if ocr {
				o, e = readPixels(ctx, src, readQuery{Kind: "export"}, mask)
			} else {
				o, e = inspectControls(ctx, src, readQuery{"button", "save"})
			}
			ch <- result{o, e}
		}()
		var msg [8]uintptr
		for {
			select {
			case got := <-ch:
				if want == "" && got.e == nil && got.o.State != "" || want != "" && (got.e != nil || got.o.State != want) {
					t.Fatalf("want %q, got %v (%v)", want, got.o, got.e)
				}
				return
			case <-ctx.Done():
				t.Fatal("worker exceeded deadline")
			default:
				ok, _, _ := winUI.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 1)
				if ok != 0 {
					winUI.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg[0])))
				} else {
					time.Sleep(time.Millisecond)
				}
			}
		}
	}
	check(false, nil, "enabled")
	winUI.NewProc("EnableWindow").Call(button, 0)
	check(false, nil, "disabled")
	check(true, nil, "complete")
	check(true, []int{0, 20, 80, 85}, "")
	makeWindow(h, "EDIT", "", 0x50000020, 30, 250, 250, 40)
	check(false, nil, "")
}
