package main

import (
	"image"
	"runtime"
	"testing"
)

// Create and immediately retire a small standalone overlay. No application
// is selected and no mouse or keyboard event is generated.
func TestNativeInkSurface(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	view := image.Rect(30, 30, 300, 180)
	for _, a := range []Action{{Kind: "circle", Amount: 110}, {Kind: "point", Text: "OpenDive"}, {Kind: "arrow"}, {Kind: "highlight"}} {
		g, err := layoutInk(view, image.Pt(110, 100), image.Pt(180, 120), a)
		if err != nil {
			t.Fatal(err)
		}
		h, err := showInk(g)
		if err != nil {
			t.Fatal(a.Kind, err)
		}
		flags, _, _ := winUI.NewProc("GetWindowLongW").Call(h, ^uintptr(19))
		winUI.NewProc("DestroyWindow").Call(h)
		const required = 0x08000000 | 0x80000 | 0x80 | 0x20
		if flags&required != required {
			t.Fatalf("%s is interactive: %x", a.Kind, flags)
		}
	}
}
