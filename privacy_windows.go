package main

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// Read only window identity, visibility and password metadata. Never use
// field contents or titles to decide whether sharing is safe.
var visitControl = syscall.NewCallback(func(h uintptr, unsafeField *bool) uintptr {
	visible, _, _ := winUI.NewProc("IsWindowVisible").Call(h)
	if visible != 0 && protectedEdit(h) {
		*unsafeField = true
		return 0
	}
	return 1
})

func init() { inspectPrivacy = desktopSafe }

func desktopSafe(p permissions) bool {
	if !trayUserDesktop() {
		return false
	}
	private := strings.Split(strings.ToLower(p.Private), ",")
	shell, _, _ := winUI.NewProc("GetShellWindow").Call()
	attr := desktopAttribute()
	next := winUI.NewProc("GetWindow")
	visible := winUI.NewProc("IsWindowVisible")
	iconic := winUI.NewProc("IsIconic")
	children := winUI.NewProc("EnumChildWindows")
	h, _, _ := winUI.NewProc("GetTopWindow").Call(0)
	if h == 0 {
		return false
	}
	seen := map[uintptr]bool{}
	for ; h != 0; h, _, _ = next.Call(h, 2) {
		if seen[h] || len(seen) > 4096 {
			return false
		}
		seen[h] = true
		show, _, _ := visible.Call(h)
		mini, _, _ := iconic.Call(h)
		if show == 0 || mini != 0 || h == shell {
			continue
		}
		_, pid := ownerOf(h)
		if pid == uint32(os.Getpid()) {
			continue
		}
		var cloaked uint32
		if attr != nil {
			attr.Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4)
		}
		if cloaked != 0 {
			continue
		}
		var rect winRect
		if ok, _, _ := getBounds.Call(h, uintptr(unsafe.Pointer(&rect))); ok == 0 {
			return false
		}
		if rect.right-rect.left <= 1 || rect.bottom-rect.top <= 1 {
			continue
		}
		t, err := inspectWindowFrame(h)
		if err != nil {
			return false
		}
		name := strings.ToLower(t.App)
		switch name {
		case "credentialuibroker.exe", "consent.exe", "logonui.exe", "lockapp.exe", "keepass.exe", "keepassxc.exe", "1password.exe", "bitwarden.exe":
			return false
		}
		for _, v := range private {
			if strings.TrimSpace(v) == name {
				return false
			}
		}
		if protectedEdit(h) {
			return false
		}
		sensitive := false
		children.Call(h, visitControl, uintptr(unsafe.Pointer(&sensitive)))
		if sensitive {
			return false
		}
	}
	return true
}
