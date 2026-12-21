package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	trayCallback = 0x8001
	trayOpen     = 0x8002
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
)

var trayTitle, trayLabel = func() (string, string) {
	if autoSetup == "yes" {
		return "OpenDive.Island.Tray.session1", "OpenDive Session"
	}
	if bundledWhisper == "yes" {
		return "OpenDive.Island.Tray.voice1", "OpenDive Voice"
	}
	return "OpenDive.Island.Tray.stitch2", "OpenDive Stitch 2"
}()

func trayString(text string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(text)
	return p
}

// The named object lives only as long as its handles, including after a crash.
// A second launch can request a window, never enable capture or pass a URL.
func claimInstance() (func(), error) {
	background := len(os.Args) == 2 && os.Args[1] == "--tray"
	return claimDesktop(background, acquireDesktop, revealIsland, retryIsland)
}

func acquireDesktop() (func(), bool, error) {
	h, _, err := winCore.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(trayString(`Local\OpenDive.Desktop`))))
	if h == 0 {
		return nil, false, err
	}
	return func() { syscall.CloseHandle(syscall.Handle(h)) }, err == syscall.ERROR_ALREADY_EXISTS, nil
}

// Never forward a launch to the legacy tray. Its show action can launch
// the full dashboard instead of the island.
func revealIsland() bool {
	window, _, _ := winUI.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(trayString("STATIC"))), uintptr(unsafe.Pointer(trayString(trayTitle))))
	if window == 0 {
		return false
	}
	ok, _, _ := winUI.NewProc("PostMessageW").Call(window, trayOpen, 0, 0)
	return ok != 0
}

func retryIsland() bool {
	body := trayString("Another copy of OpenDive is running or starting.\r\n\r\nOpen the hidden icons near the clock, right-click OpenDive and choose Quit OpenDive. Then click Retry to launch the island.\r\n\r\nCancel leaves the running copy open.")
	title := trayString("OpenDive Island")
	result, _, _ := winUI.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 0x10035) // SETFOREGROUND | ICONWARNING | RETRYCANCEL
	return result == 4                                                                                                           // IDRETRY
}

func startupCommand() string {
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return ""
	}
	return `"` + exe + `" --tray`
}

func trayStartup() bool {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, trayString(runKey), 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	var data [261]uint16
	var kind uint32
	size := uint32(unsafe.Sizeof(data))
	err := syscall.RegQueryValueEx(key, trayString("OpenDive"), nil, &kind, (*byte)(unsafe.Pointer(&data[0])), &size)
	cmd := startupCommand()
	return err == nil && kind == syscall.REG_SZ && cmd != "" && strings.EqualFold(syscall.UTF16ToString(data[:]), cmd)
}

// Store only the absolute executable path and tray flag, never a browser
// session, microphone permission, API key or provider choice.
func setTrayStartup(on bool) error {
	var key syscall.Handle
	adv := syscall.NewLazyDLL("advapi32.dll")
	status, _, _ := adv.NewProc("RegCreateKeyExW").Call(syscall.HKEY_CURRENT_USER, uintptr(unsafe.Pointer(trayString(runKey))), 0, 0, 0, syscall.KEY_SET_VALUE, 0, uintptr(unsafe.Pointer(&key)), 0)
	if status != 0 {
		return errors.New("could not access Windows sign-in preferences")
	}
	defer syscall.RegCloseKey(key)
	name := trayString("OpenDive")
	if on {
		cmd := startupCommand()
		buf, err := syscall.UTF16FromString(cmd)
		if cmd == "" || err != nil || len(buf) > 261 {
			return errors.New("move OpenDive to a shorter path before enabling sign-in")
		}
		status, _, _ = adv.NewProc("RegSetValueExW").Call(uintptr(key), uintptr(unsafe.Pointer(name)), 0, syscall.REG_SZ, uintptr(unsafe.Pointer(&buf[0])), uintptr(2*len(buf)))
	} else {
		status, _, _ = adv.NewProc("RegDeleteValueW").Call(uintptr(key), uintptr(unsafe.Pointer(name)))
		if status == uintptr(syscall.ERROR_FILE_NOT_FOUND) {
			return nil
		}
	}
	if status != 0 {
		return errors.New("could not update Windows sign-in preferences")
	}
	return nil
}

// NOTIFYICONDATAW for the supported x64 desktop.
type trayIcon struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloon             uintptr
}

func trayMenu(h uintptr, s *service) {
	menu, _, _ := winUI.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer winUI.NewProc("DestroyMenu").Call(menu)
	add := func(flags, id uintptr, text string) {
		winUI.NewProc("AppendMenuW").Call(menu, flags, id, uintptr(unsafe.Pointer(trayString(text))))
	}
	add(3, 0, s.trayStatus())
	add(0x800, 0, "")
	items := []struct{ title, action string }{
		{"&Show island", "show"}, {"Advanced &console", "open"}, {"&Pause all capture", "pause"}, {"&Settings", "settings"}, {"&Quit OpenDive", "quit"},
	}
	for n, item := range items {
		add(0, uintptr(n+1), item.title)
	}
	p, err := winCursor()
	if err != nil {
		return
	}
	winUI.NewProc("SetForegroundWindow").Call(h)
	// Return the selection directly so unsolicited WM_COMMAND cannot start audio.
	id, _, _ := winUI.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(p.x), uintptr(p.y), 0, h, 0)
	winUI.NewProc("PostMessageW").Call(h, 0, 0, 0)
	if id > 0 && id <= uintptr(len(items)) {
		s.trayAction(items[id-1].action)
	}
}

// Reconnecting to a Windows session can leave the lock screen active.
// Only allow a reconnect to clear the lock when the user desktop is visible.
func trayUserDesktop() bool {
	const desktopReadObjects = 1
	const userObjectName = 2
	h, _, _ := winUI.NewProc("OpenInputDesktop").Call(0, 0, desktopReadObjects)
	if h == 0 {
		return false
	}
	defer winUI.NewProc("CloseDesktop").Call(h)
	var name [64]uint16
	var size uint32
	ok, _, _ := winUI.NewProc("GetUserObjectInformationW").Call(h, userObjectName, uintptr(unsafe.Pointer(&name[0])), unsafe.Sizeof(name), uintptr(unsafe.Pointer(&size)))
	return ok != 0 && strings.EqualFold(syscall.UTF16ToString(name[:]), "Default")
}

func startTray(s *service) bool {
	ready := make(chan bool, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(ready)
		runTray(s, ready)
	}()
	return <-ready
}

func runTray(s *service, ready chan<- bool) {
	dir, err := speechSystemDir()
	if err != nil {
		return
	}
	shell := syscall.NewLazyDLL(filepath.Join(dir, "shell32.dll"))
	wts := syscall.NewLazyDLL(filepath.Join(dir, "wtsapi32.dll"))
	notify := shell.NewProc("Shell_NotifyIconW")
	register := wts.NewProc("WTSRegisterSessionNotification")
	if notify.Find() != nil || register.Find() != nil {
		return
	}
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x80, uintptr(unsafe.Pointer(trayString("STATIC"))), uintptr(unsafe.Pointer(trayString(trayTitle))), 0x80000000, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		return
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	instance, _, _ := winCore.NewProc("GetModuleHandleW").Call(0)
	icon, _, _ := winUI.NewProc("LoadIconW").Call(instance, 1)
	if icon == 0 {
		icon, _, _ = winUI.NewProc("LoadIconW").Call(0, 32512)
	}
	data := trayIcon{window: h, id: 1, flags: 7, callback: trayCallback, icon: icon}
	data.size = uint32(unsafe.Sizeof(data))
	var last string
	update := func(refresh bool) bool {
		tip := trayLabel + " · " + s.trayStatus()
		if s.island.ready.Load() && !s.islandLive.Load() {
			tip = trayLabel + " · Basic mode (WebView2 unavailable) · " + s.trayStatus()
		}
		if !refresh && tip == last {
			return true
		}
		buf, _ := syscall.UTF16FromString(tip)
		clear(data.tip[:])
		copy(data.tip[:127], buf)
		// TaskbarCreated also fires on display changes when the icon may
		// still exist. Modify first to avoid treating a duplicate as loss.
		var result uintptr
		if last != "" {
			result, _, _ = notify.Call(1, uintptr(unsafe.Pointer(&data))) // NIM_MODIFY
		}
		if result == 0 {
			result, _, _ = notify.Call(0, uintptr(unsafe.Pointer(&data))) // NIM_ADD
		}
		if result != 0 {
			last = tip
		}
		return result != 0
	}
	taskbar, _, _ := winUI.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(trayString("TaskbarCreated"))))
	if taskbar == 0 {
		return
	}
	var previous uintptr
	proc := syscall.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
		switch msg {
		case taskbar:
			if !update(true) {
				winUI.NewProc("PostQuitMessage").Call(0)
			}
		case 0x113: // WM_TIMER
			if !update(false) {
				winUI.NewProc("PostQuitMessage").Call(0)
			}
		case 0x2b1: // WM_WTSSESSION_CHANGE
			switch w {
			case 2, 4, 7: // console disconnect, remote disconnect, lock
				winUI.NewProc("EndMenu").Call()
				s.trayAction("lock")
			case 1, 3: // console or remote reconnect
				if trayUserDesktop() {
					s.trayAction("unlock")
				}
			case 8: // WTS_SESSION_UNLOCK
				s.trayAction("unlock")
			}
		case trayOpen:
			s.trayAction("show")
		case trayCallback:
			switch l {
			case 0x202, 0x205, 0x7b, 0x400, 0x401: // mouse, context menu or keyboard
				trayMenu(hwnd, s)
			}
		case 0x16: // WM_ENDSESSION, after logoff or shutdown is confirmed
			if w != 0 {
				s.trayAction("quit")
			}
		case 0x10: // WM_CLOSE
			winUI.NewProc("EndMenu").Call()
			winUI.NewProc("PostQuitMessage").Call(0)
		default:
			v, _, _ := winUI.NewProc("CallWindowProcW").Call(previous, hwnd, msg, w, l)
			return v
		}
		return 0
	})
	subclass := winUI.NewProc("SetWindowLongPtrW")
	previous, _, _ = subclass.Call(h, ^uintptr(3), proc)
	if previous == 0 {
		return
	}
	defer subclass.Call(h, ^uintptr(3), previous)
	if ok, _, _ := register.Call(h, 0); ok == 0 {
		return
	}
	defer wts.NewProc("WTSUnRegisterSessionNotification").Call(h)
	if timer, _, _ := winUI.NewProc("SetTimer").Call(h, 1, 1000, 0); timer == 0 {
		return
	}
	defer winUI.NewProc("KillTimer").Call(h, 1)
	if !update(true) {
		return
	}
	defer notify.Call(2, uintptr(unsafe.Pointer(&data)))
	stop := context.AfterFunc(s.ctx, func() { winUI.NewProc("PostMessageW").Call(h, 0x10, 0, 0) })
	defer stop()
	ready <- true
	var m struct {
		window  uintptr
		kind    uint32
		w, l    uintptr
		time    uint32
		pt      winPoint
		private uint32
	}
	get := winUI.NewProc("GetMessageW")
	dispatch := winUI.NewProc("DispatchMessageW")
	for {
		ok, _, _ := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ok) <= 0 {
			break
		}
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	if s.ctx.Err() == nil {
		s.trayAction("lost")
	}
}
