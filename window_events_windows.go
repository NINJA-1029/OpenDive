package main

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

type windowNotice struct {
	window uintptr
	events chan<- struct{}
}

var notices sync.Map

// One callback for the process. Windows delivers out-of-context events on
// the installing thread. Never query UIA or capture pixels in the callback.
var onWindowEvent = syscall.NewCallback(func(hook, event, hwnd, object, child, thread, stamp uintptr) uintptr {
	v, ok := notices.Load(hook)
	if !ok || hwnd == 0 || int32(object) == -8 || int32(object) == -9 {
		return 0
	}
	switch event {
	case 3, 0x8002, 0x8003, 0x8005, 0x800a, 0x800b, 0x800c, 0x800e, 0x8015:
	default:
		return 0
	}
	n := v.(windowNotice)
	root, _, _ := getRoot.Call(hwnd, 2)
	if hwnd == n.window || root == n.window {
		select {
		case n.events <- struct{}{}:
		default:
		}
	}
	return 0
})

func init() {
	subscribeWindow = func(id string, events chan<- struct{}) func() {
		target, err := lookupWindow(id)
		if err != nil {
			return func() {}
		}
		done, stop := make(chan struct{}), make(chan struct{})
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			defer close(done)
			set := winUI.NewProc("SetWinEventHook")
			for _, pair := range [][2]uintptr{{3, 3}, {0x8002, 0x8015}} {
				h, _, _ := set.Call(pair[0], pair[1], 0, onWindowEvent, uintptr(target.pid), 0, 2)
				if h != 0 {
					notices.Store(h, windowNotice{target.handle, events})
					defer notices.Delete(h)
					defer winUI.NewProc("UnhookWinEvent").Call(h)
				}
			}
			var msg [64]byte
			peek := winUI.NewProc("PeekMessageW")
			wait := winUI.NewProc("MsgWaitForMultipleObjectsEx")
			for {
				select {
				case <-stop:
					return
				default:
				}
				r, _, _ := wait.Call(0, 0, 125, 0x04ff, 4)
				if uint32(r) == 0xffffffff {
					return
				}
				for i := 0; i < 32; i++ {
					got, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 1)
					if got == 0 {
						break
					}
					winUI.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg[0])))
				}
			}
		}()
		return func() { close(stop); <-done }
	}
}
