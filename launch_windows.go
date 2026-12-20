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

func init() {
	inspectComponents = func() components {
		var c components
		var version struct {
			Size, Major, Minor, Build, Platform uint32
			ServicePack                         [128]uint16
		}
		version.Size = uint32(unsafe.Sizeof(version))
		if status, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&version))); status == 0 {
			c.Build = version.Build
		}
		if api, err := audioAPI(); err == nil {
			defer syscall.FreeLibrary(syscall.Handle(api.Handle()))
			in, _, _ := api.NewProc("waveInGetNumDevs").Call()
			out, _, _ := api.NewProc("waveOutGetNumDevs").Call()
			c.Input, c.Output = in > 0, out > 0
		}
		if dir, err := speechSystemDir(); err == nil {
			_, err = os.Stat(filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"))
			c.PowerShell = err == nil
			matches, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), "Microsoft.NET", "assembly", "GAC_MSIL", "System.Speech", "*", "System.Speech.dll"))
			c.Speech = len(matches) > 0
		}
		return c
	}
}
