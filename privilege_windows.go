package main

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

func init() {
	standardUser = func() bool {
		return unelevated(windows.GetCurrentProcessToken())
	}
}
func unelevated(token windows.Token) bool {
	var elevated, size uint32
	err := windows.GetTokenInformation(token, windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &size)
	return err == nil && size == 4 && elevated == 0
}
