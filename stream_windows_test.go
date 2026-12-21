package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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
	// The child always supplies a typed mask, even for a nil rectangle.
	// Exercise the same OCR and redaction path before starting the stream
	// so first-use Windows OCR initialization happens during setup.
	setup := context.WithValue(t.Context(), maskKey{}, []int(nil))
	readyBy := time.Now().Add(10 * time.Second)
	for {
		pump()
		if _, err := renderWindow(setup, target.ID); err == nil {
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
	// Allow two successful five-second worker budgets and a third
	// observation of the invalidated selection. Never retry a live failure.
	deadline := time.Now().Add(16 * time.Second)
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

func TestCaptureSubprocess(t *testing.T) {
	if len(os.Args) < 2 {
		return
	}
	switch os.Args[len(os.Args)-1] {
	case "stall-A":
		if err := os.WriteFile(os.Args[len(os.Args)-2], []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			os.Exit(2)
		}
		time.Sleep(10 * time.Second)
		os.Stdout.WriteString("late A")
	case "frame-B":
		os.Stdout.WriteString("B")
	default:
		return
	}
	os.Exit(0)
}

// K32GetProcessMemoryInfo returns PROCESS_MEMORY_COUNTERS_EX. Sample the
// parent after Wait so a new child cannot hide a retained process handle.
func captureResources(t *testing.T) (uint32, uintptr) {
	t.Helper()
	var handles uint32
	var mem struct {
		size, faults uint32
		counters     [9]uintptr
	}
	mem.size = uint32(unsafe.Sizeof(mem))
	self := ^uintptr(0)
	if ok, _, err := winCore.NewProc("GetProcessHandleCount").Call(self, uintptr(unsafe.Pointer(&handles))); ok == 0 {
		t.Fatal(err)
	}
	if ok, _, err := winCore.NewProc("K32GetProcessMemoryInfo").Call(self, uintptr(unsafe.Pointer(&mem)), uintptr(mem.size)); ok == 0 {
		t.Fatal(err)
	}
	return handles, mem.counters[8]
}

func TestRepeatedCaptureRecovery(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Other Windows tests create GUI threads and asynchronous workers.
	// Measure only this fixture in a fresh process with a warmed runtime.
	if os.Args[len(os.Args)-1] != "isolated-recovery" {
		cmd := exec.CommandContext(t.Context(), exe, "-test.v", "-test.run=^TestRepeatedCaptureRecovery$", "--", "isolated-recovery")
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	const warmup = 6
	var baselineHandles uint32
	var baselineBytes uintptr
	for cycle := range warmup + 24 {
		ready := filepath.Join(t.TempDir(), "started")
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() {
			_, err := runFrame(ctx, exe, []string{"-test.run=^TestCaptureSubprocess$", "--", ready, "stall-A"}, nil)
			result <- err
		}()
		start := time.Now()
		var pid int
		for {
			data, err := os.ReadFile(ready)
			if err == nil && len(data) > 0 {
				pid, err = strconv.Atoi(string(data))
				if err != nil {
					cancel()
					t.Fatal(err)
				}
				break
			}
			if time.Since(start) > 4*time.Second {
				cancel()
				t.Fatal("A did not start")
			}
			time.Sleep(10 * time.Millisecond)
		}
		process, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		since := time.Now()
		cancel()
		stopped, waitErr := syscall.WaitForSingleObject(process, 1500)
		syscall.CloseHandle(process)
		if waitErr != nil || stopped != syscall.WAIT_OBJECT_0 {
			t.Fatal("stalled helper still running", stopped, waitErr)
		}
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		b, err := runFrame(t.Context(), exe, []string{"-test.run=^TestCaptureSubprocess$", "--", "frame-B"}, nil)
		if err != nil || string(b) != "B" || len(captureSlot) != 0 {
			t.Fatal(string(b), err)
		}
		elapsed := time.Since(since)
		if elapsed > 5500*time.Millisecond {
			t.Fatal("recovery exceeded bound", elapsed)
		}
		if cycle < warmup {
			continue
		}
		runtime.GC()
		handles, private := captureResources(t)
		t.Logf("cycle %d, B ready in %v, handles %d, private bytes %d", cycle-warmup, elapsed, handles, private)
		if cycle == warmup {
			baselineHandles, baselineBytes = handles, private
		}
		if handles > baselineHandles+16 || private > baselineBytes+32<<20 {
			t.Fatal("resources grew beyond the fixture budget")
		}
	}
}
