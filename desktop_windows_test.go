package main

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestWindowsABI(t *testing.T) {
	if unsafe.Sizeof(inputRecord{}) != 40 || unsafe.Sizeof(guiThreadInfo{}) != 72 || unsafe.Sizeof(dibHeader{}) != 40 {
		t.Fatal("unexpected Windows structure layout")
	}
	target := winTarget{Window: Window{Width: 201, Height: 101}, area: winRect{-200, -100, 1, 1}}
	if target.point(500, 500) != (winPoint{-100, -50}) || target.point(1000, 1000) != (winPoint{}) {
		t.Fatal("incorrect mapping on secondary display")
	}
	p := winPoint{-2, -1}
	if p.pair() != 0xfffffffffffffffe || p.words() != 0xfffffffe {
		t.Fatal("coordinate packing")
	}
	for k := range vkByName {
		if k == "ctrl" || k == "shift" || k == "alt" {
			continue
		}
		if _, e := chord("ctrl+shift+" + k); e != nil {
			t.Fatal(k, e)
		}
	}
	if _, e := chord("a+ctrl"); e == nil {
		t.Fatal("accepted a malformed shortcut")
	}
	if e := openBuiltIn("invalid"); e == nil {
		t.Fatal("accepted unsupported executable")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := perform(ctx, "", "drive", Action{Kind: "type", Text: "example"}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}

// Exercise GDI and the real Windows message queue without touching other apps.
// The window belongs to this test's locked thread for its entire lifetime.
func TestNativeWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initDesktop()
	create := func(class, title string, parent, style uintptr) uintptr {
		name, _ := syscall.UTF16PtrFromString(class)
		caption, _ := syscall.UTF16PtrFromString(title)
		h, _, err := winUI.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(caption)), style, 12, 12, 360, 150, parent, 0, 0, 0)
		if h == 0 {
			t.Fatalf("create %s: %v", class, err)
		}
		return h
	}
	h := create("STATIC", "OpenDive test", 0, 0x10cf0000)
	defer winUI.NewProc("DestroyWindow").Call(h)
	edit := create("EDIT", "", h, 0x50800000)
	winUI.NewProc("SetFocus").Call(edit)
	winUI.NewProc("UpdateWindow").Call(h)
	target, e := inspectWindow(h)
	if e != nil {
		t.Fatal(e)
	}
	if !target.owns(edit) || target.owns(0) {
		t.Fatal("target binding")
	}
	if _, e := lookupWindow(target.ID + "!"); e == nil {
		t.Fatal("accepted modified identity")
	}
	ctx := context.Background()
	b, e := renderWindow(ctx, target.ID)
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := jpeg.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width != target.Width || cfg.Height != target.Height {
		t.Fatal(cfg, e)
	}
	if e := perform(ctx, target.ID, "background", Action{Kind: "press", Key: "ctrl+s"}); e == nil {
		t.Fatal("posted a modified shortcut")
	}
	const sample = "Test λ"
	if e := perform(ctx, target.ID, "background", Action{Kind: "type", Text: sample}); e != nil {
		t.Fatal(e)
	}
	var msg [8]uintptr
	peek := winUI.NewProc("PeekMessageW")
	dispatch := winUI.NewProc("DispatchMessageW")
	for {
		r, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), edit, 0x102, 0x102, 1)
		if r == 0 {
			break
		}
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
	var text [128]uint16
	winUI.NewProc("GetWindowTextW").Call(edit, uintptr(unsafe.Pointer(&text)), uintptr(len(text)))
	if actual := syscall.UTF16ToString(text[:]); actual != sample {
		t.Fatalf("wrong text %q", actual)
	}
	winUI.NewProc("ShowWindow").Call(h, 0)
	if _, e := lookupWindow(target.ID); e == nil {
		t.Fatal("accepted hidden window")
	}
}
