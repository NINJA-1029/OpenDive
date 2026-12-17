package main

import (
	"context"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestVoiceEventBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	// Compile the real callback bridge without opening a capture device.
	script := speechSetup + speechEvents + `
[OpenDiveEvents]::Emit("partial","hello")
[OpenDiveEvents]::Emit("final","hello there")
`
	var events []string
	err := readPhrases(ctx, script, func(line string) { events = append(events, line) })
	if err != nil || len(events) != 2 || events[0] != "partial|hello" || events[1] != "final|hello there" {
		t.Fatal(events, err)
	}
}
func TestIslandSurface(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := syscall.UTF16PtrFromString("STATIC")
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x08080088, uintptr(unsafe.Pointer(name)), 0, 0x80000100, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("no window")
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	for _, phase := range []string{"Starting", "Listening", "Hearing", "Thinking", "Speaking"} {
		if err := paintIsland(h, winPoint{10, 10}, winPoint{246, 46}, phase, time.Now()); err != nil {
			t.Fatal(phase, err)
		}
	}
}
