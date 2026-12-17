package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

func openUI(url string) error {
	for _, base := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		root := os.Getenv(base)
		if !filepath.IsAbs(root) {
			continue
		}
		for _, binary := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			file := filepath.Join(root, binary)
			if _, err := os.Stat(file); err != nil {
				continue
			}
			cmd := exec.Command(file, "--app="+url, "--window-size=1140,840", "--no-first-run")
			if err := cmd.Start(); err == nil {
				_ = cmd.Process.Release()
				return nil
			}
		}
	}
	var buf [512]uint16
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return errors.New("system folder unavailable")
	}
	shell := syscall.NewLazyDLL(filepath.Join(syscall.UTF16ToString(buf[:n]), "shell32.dll"))
	ptr, _ := syscall.UTF16PtrFromString(url)
	ok, _, _ := shell.NewProc("ShellExecuteW").Call(0, 0, uintptr(unsafe.Pointer(ptr)), 0, 0, 1)
	if ok <= 32 {
		return errors.New("no browser")
	}
	return nil
}
func showError(message string) {
	title, _ := syscall.UTF16PtrFromString("OpenDive")
	body, _ := syscall.UTF16PtrFromString(message)
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 16)
}
