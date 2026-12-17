package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// Known Folder IDs follow the user's redirected or localized Windows folders.
var knownDirs = map[string]syscall.GUID{
	"desktop":   {Data1: 0xB4BFCC3A, Data2: 0xDB2C, Data3: 0x424C, Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}},
	"documents": {Data1: 0xFDD39AD0, Data2: 0x238F, Data3: 0x46AF, Data4: [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7}},
	"downloads": {Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}},
	"pictures":  {Data1: 0x33E28130, Data2: 0x4E1E, Data3: 0x4676, Data4: [8]byte{0x83, 0x5A, 0x98, 0x39, 0x5C, 0x3B, 0xC3, 0xBB}},
}

func openDesktopItem(name string) error {
	var sys [512]uint16
	n, _, _ := winCore.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&sys[0])), uintptr(len(sys)))
	if n == 0 || n >= uintptr(len(sys)) {
		return errors.New("Windows system directory unavailable")
	}
	dir := syscall.UTF16ToString(sys[:n])
	shell := syscall.NewLazyDLL(filepath.Join(dir, "shell32.dll"))
	ole := syscall.NewLazyDLL(filepath.Join(dir, "ole32.dll"))
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 6); int32(hr) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
	}
	var item *uint16
	if guid, ok := knownDirs[name]; ok {
		hr, _, _ := shell.NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(&guid)), 0, 0, uintptr(unsafe.Pointer(&item)))
		if item != nil {
			defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(item)))
		}
		if int32(hr) < 0 || item == nil {
			return errors.New("Windows could not find the selected folder")
		}
	} else {
		switch name {
		case "settings":
			name = "ms-settings:"
		case "clock":
			name = "ms-clock:"
		default:
			if !webTarget(name) {
				return errors.New("unsupported destination")
			}
		}
		var err error
		item, err = syscall.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
	}
	// The destination is one data argument. No shell interpreter or custom
	// parameters are involved, even for URLs with a query string.
	verb, _ := syscall.UTF16PtrFromString("open")
	ok, _, _ := shell.NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(item)), 0, 0, 1)
	if ok <= 32 {
		return errors.New("Windows could not open this destination. Check your default apps")
	}
	return nil
}
