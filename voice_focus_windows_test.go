package main

import (
	"context"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Move focus during the pacing wait after the first character. Keep all
// window operations on the owning thread without racing a timer.
type focusSwitchContext struct {
	context.Context
	switchOnce func()
}

func (c *focusSwitchContext) Done() <-chan struct{} {
	if c.switchOnce != nil {
		switchFocus := c.switchOnce
		c.switchOnce = nil
		switchFocus()
	}
	return c.Context.Done()
}

func TestVoiceDisposableEditors(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initDesktop()
	create := func(class string, parent, style uintptr) uintptr {
		name, _ := syscall.UTF16PtrFromString(class)
		h, _, err := winUI.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), 0, style, 12, 12, 360, 150, parent, 0, 0, 0)
		if h == 0 {
			t.Fatalf("create %s: %v", class, err)
		}
		return h
	}
	first := create("STATIC", 0, 0x10cf0000)
	defer winUI.NewProc("DestroyWindow").Call(first)
	a := create("EDIT", first, 0x50800000)
	sibling := create("EDIT", first, 0x50800000)
	second := create("STATIC", 0, 0x10cf0000)
	defer winUI.NewProc("DestroyWindow").Call(second)
	b := create("EDIT", second, 0x50800000)
	focus := func(window, control uintptr) voiceFocus {
		winUI.NewProc("SetForegroundWindow").Call(window)
		winUI.NewProc("SetFocus").Call(control)
		if h, _, _ := getFront.Call(); h != window {
			t.Skip("Windows denied foreground access to the disposable editor")
		}
		f := foregroundFocus()
		if f.window != window || f.control != control || !f.matches(f) {
			t.Fatalf("unable to bind test editor: %+v", f)
		}
		return f
	}
	checkText := func(h uintptr, want string) {
		var text [64]uint16
		winUI.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))
		if got := syscall.UTF16ToString(text[:]); got != want {
			t.Fatalf("editor %x got %q, want %q", h, got, want)
		}
	}
	// Simulate recognition starting in one editor and ending in another.
	focus(first, a)
	reply := make(chan string, 1)
	v := conversation{
		ctx: t.Context(), events: make(chan voiceEvent, 8), settle: time.Millisecond,
		focus: foregroundFocus, publish: func(string, string) {},
		act: func(context.Context, Action, voiceFocus) error {
			t.Error("stale target made it to input dispatch")
			return inactive
		},
		say: func(_ context.Context, text string) error { reply <- text; return nil },
	}
	v.send(voiceEvent{kind: "start"})
	focus(second, b)
	v.send(voiceEvent{kind: "final", text: "OpenDive type sample"})
	done := make(chan string, 1)
	go func() { done <- v.loop() }()
	awaitVoice(t, reply)
	v.send(voiceEvent{kind: "final", text: "stop listening"})
	awaitVoice(t, done)
	checkText(a, "")
	checkText(b, "")

	expected := focus(first, a)
	target, err := inspectWindowFrame(first)
	if err != nil {
		t.Fatal(err)
	}
	focus(first, sibling)
	if err := target.typeVoice(t.Context(), "wrong", expected); err == nil {
		t.Fatal("accepted another field")
	}
	checkText(a, "")
	checkText(sibling, "")
	focus(first, a)
	ctx := &focusSwitchContext{Context: t.Context(), switchOnce: func() { focus(second, b) }}
	if err := target.typeVoice(ctx, "abc", expected); err == nil {
		t.Fatal("typing continued after focus changed")
	}
	checkText(a, "a")
	checkText(b, "")
}
