package main

import (
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func TestIslandKeyboardActions(t *testing.T) {
	for _, tc := range []struct {
		id     uintptr
		action string
	}{{islandOpenID, "open"}, {islandDockID, "dock"}, {^uintptr(0), ""}} {
		if got := islandKey(tc.id); got != tc.action {
			t.Errorf("hotkey %d dispatched %q, expected %q", tc.id, got, tc.action)
		}
	}
}

// Exercise the native window name without changing focus or system preferences.
func TestIslandAccessibleStatus(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := syscall.UTF16PtrFromString("STATIC")
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x08080088, uintptr(unsafe.Pointer(name)), 0, 0x80000100, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("cannot create status window")
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	for _, phase := range []string{"Listening", "Speaking", "Sharing", "Stopping"} {
		label := islandAccessibleName(phase, "openai")
		setIslandName(h, label)
		if got := islandTitle(h); got != label {
			t.Fatalf("native title %q, expected %q", got, label)
		}
		for _, term := range []string{phase, "OpenAI", "Stop", "Esc"} {
			if !strings.Contains(strings.ToLower(label), strings.ToLower(term)) {
				t.Errorf("%q missing %q", label, term)
			}
		}
	}
	if label := islandAccessibleName("untrusted transcript", "untrusted endpoint"); strings.Contains(label, "untrusted") {
		t.Errorf("untrusted data in window name: %q", label)
	}
}

func TestIslandMotionPolicy(t *testing.T) {
	for _, phase := range []string{"Listening", "Speaking", "Thinking", "Hearing", "Sharing", "Stopping"} {
		if islandAnimated(phase, true) {
			t.Errorf("reduced motion ignored for %q", phase)
		}
		animated := phase == "Speaking" || phase == "Thinking" || phase == "Hearing"
		if islandAnimated(phase, false) != animated {
			t.Errorf("incorrect animation policy for %q", phase)
		}
	}
}

func TestIslandNativePlacement(t *testing.T) {
	docked, ok := placeIsland(winPoint{}, winPoint{}, true)
	if !ok || docked.size.x <= docked.size.y || docked.size.y <= 0 {
		t.Fatalf("no usable primary work area: %+v", docked)
	}
	grab := winPoint{docked.size.x / 2, docked.size.y / 2}
	center := winPoint{docked.origin.x + grab.x, docked.origin.y + grab.y}
	placed, ok := placeIsland(center, grab, false)
	if !ok || placed != docked {
		t.Fatalf("layout changed without moving: %+v -> %+v", docked, placed)
	}
}

func TestIslandDragFromNegativeDesktop(t *testing.T) {
	origin, grab := winPoint{-950, -400}, winPoint{40, 20}
	if !unmovedIsland(winPoint{-909, -381}, origin, grab) {
		t.Error("ordinary click treated as drag")
	}
	for _, p := range []winPoint{{-918, -380}, {-910, -370}, {0, 0}} {
		if unmovedIsland(p, origin, grab) {
			t.Errorf("drag to %v treated as click", p)
		}
	}
}
