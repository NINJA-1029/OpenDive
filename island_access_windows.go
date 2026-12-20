package main

import (
	"syscall"
	"unsafe"
)

// The island is a nonactivating STATIC. Its window name is also its accessible
// name. Never put recognized speech, model replies or endpoints in that name.
func islandAccessibleName(phase, vendor string) string {
	switch phase {
	case "Starting", "Listening", "Hearing", "Finishing", "Thinking", "Speaking", "Sharing", "Stopping", "Stopped", "Paused":
	default:
		phase = "Voice status unknown"
	}
	return "OpenDive. " + phase + ". " + islandDestination(vendor) + ". Stop with Esc."
}

func setIslandName(h uintptr, name string) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	if ok, _, _ := winUI.NewProc("SetWindowTextW").Call(h, uintptr(unsafe.Pointer(p))); ok != 0 {
		// EVENT_OBJECT_NAMECHANGE for the window itself (OBJID_WINDOW).
		winUI.NewProc("NotifyWinEvent").Call(0x800c, h, 0, 0)
	}
}

func islandReducedMotion() bool {
	const spiGetClientAreaAnimation = 0x1042
	var enabled int32
	ok, _, _ := winUI.NewProc("SystemParametersInfoW").Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	return ok == 0 || enabled == 0
}

func islandAnimated(phase string, reduced bool) bool {
	return !reduced && (phase == "Hearing" || phase == "Speaking" || phase == "Thinking")
}

const (
	islandPinID  = 0x4f48
	islandHideID = 0x4f49
	islandTypeID = 0x4f47
	islandOpenID = 0x4f45
	islandDockID = 0x4f46
)

func islandKey(id uintptr) string {
	switch id {
	case islandPinID:
		return "pin"
	case islandHideID:
		return "hide"
	case islandTypeID:
		return "type"
	case islandOpenID:
		return "open"
	case islandDockID:
		return "dock"
	}
	return ""
}

// Register once, including the shortcut to restore a hidden bar, on the island's message thread. A conflict
// must never remove another registration. Esc stays with the service monitor.
func registerIslandKeys() func() {
	const modifiers = 0x4000 | 0x0002 | 0x0001 // MOD_NOREPEAT | MOD_CONTROL | MOD_ALT
	register := winUI.NewProc("RegisterHotKey")
	var registered []uintptr
	for _, k := range [...]struct{ id, key uintptr }{{islandPinID, 'P'}, {islandHideID, 'H'}, {islandTypeID, 'T'}, {islandOpenID, 'O'}, {islandDockID, 'D'}} {
		if ok, _, _ := register.Call(0, k.id, modifiers, k.key); ok != 0 {
			registered = append(registered, k.id)
		}
	}
	return func() {
		for _, id := range registered {
			winUI.NewProc("UnregisterHotKey").Call(0, id)
		}
		registered = nil
	}
}
