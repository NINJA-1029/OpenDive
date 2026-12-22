package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	winUI        = syscall.NewLazyDLL("user32.dll")
	winCore      = syscall.NewLazyDLL("kernel32.dll")
	winGDI       = syscall.NewLazyDLL("gdi32.dll")
	staleWindow  = errors.New("window closed, minimized or resized — refresh and select it again")
	escKey       = winUI.NewProc("GetAsyncKeyState")
	getOwner     = winUI.NewProc("GetWindowThreadProcessId")
	getBounds    = winUI.NewProc("GetWindowRect")
	getFront     = winUI.NewProc("GetForegroundWindow")
	getRoot      = winUI.NewProc("GetAncestor")
	getFocusInfo = winUI.NewProc("GetGUIThreadInfo")
	getPos       = winUI.NewProc("GetCursorPos")
)

func initDesktop() {
	awareness := winUI.NewProc("SetProcessDpiAwarenessContext")
	if awareness.Find() == nil {
		if ok, _, _ := awareness.Call(^uintptr(3)); ok != 0 {
			return
		} // per-monitor v2
	}
	winUI.NewProc("SetProcessDPIAware").Call()
}
func downNow(v uintptr) bool { r, _, _ := escKey.Call(v); return r&0x8000 != 0 }
func escapeDown() bool       { return downNow(27) }

type winRect struct{ left, top, right, bottom int32 }
type winPoint struct{ x, y int32 }

func (p winPoint) pair() uintptr  { return uintptr(uint32(p.x)) | uintptr(uint32(p.y))<<32 }
func (p winPoint) words() uintptr { return uintptr(uint16(p.x)) | uintptr(uint16(p.y))<<16 }

type winTarget struct {
	Window
	handle, thread uintptr
	pid            uint32
	processBorn    uint64
	area           winRect
}

func ownerOf(hwnd uintptr) (uintptr, uint32) {
	var pid uint32
	thread, _, _ := getOwner.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return thread, pid
}
func (t winTarget) owns(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	root, _, _ := getRoot.Call(hwnd, 2)
	_, pid := ownerOf(hwnd)
	return root == t.handle && pid == t.pid
}
func (t winTarget) point(x, y int) winPoint {
	return winPoint{t.area.left + int32((x*(t.Width-1)+500)/1000), t.area.top + int32((y*(t.Height-1)+500)/1000)}
}

func processBirth(proc syscall.Handle) uint64 {
	var born, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(proc, &born, &exited, &kernel, &user) != nil || exited != (syscall.Filetime{}) {
		return 0
	}
	return uint64(born.HighDateTime)<<32 | uint64(born.LowDateTime)
}

// Voice needs identity and geometry only. A title can contain document text.
func inspectWindowFrame(hwnd uintptr) (winTarget, error) {
	t := winTarget{handle: hwnd}
	visible, _, _ := winUI.NewProc("IsWindowVisible").Call(hwnd)
	iconic, _, _ := winUI.NewProc("IsIconic").Call(hwnd)
	if visible == 0 || iconic != 0 {
		return t, staleWindow
	}
	t.thread, t.pid = ownerOf(hwnd)
	proc, err := syscall.OpenProcess(0x1000, false, t.pid)
	if err != nil {
		return t, staleWindow
	}
	defer syscall.CloseHandle(proc)
	t.processBorn = processBirth(proc)
	if t.processBorn == 0 {
		return t, staleWindow
	}
	var exe [1024]uint16
	size := uint32(len(exe))
	ok, _, _ := winCore.NewProc("QueryFullProcessImageNameW").Call(uintptr(proc), 0, uintptr(unsafe.Pointer(&exe[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return t, staleWindow
	}
	t.App = filepath.Base(syscall.UTF16ToString(exe[:size]))
	if r, _, _ := getBounds.Call(hwnd, uintptr(unsafe.Pointer(&t.area))); r == 0 {
		return t, staleWindow
	}
	t.Width, t.Height = int(t.area.right-t.area.left), int(t.area.bottom-t.area.top)
	if t.Width <= 1 || t.Height <= 1 {
		return t, staleWindow
	}
	t.ID = fmt.Sprintf("%x-%x-%x-%x-%dx%d", hwnd, t.pid, t.thread, t.processBorn, t.Width, t.Height)
	return t, nil
}

func inspectWindow(hwnd uintptr) (winTarget, error) {
	t, err := inspectWindowFrame(hwnd)
	if err != nil {
		return t, err
	}
	var title [1024]uint16
	n, _, _ := winUI.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	if n == 0 {
		return t, staleWindow
	}
	t.Title = syscall.UTF16ToString(title[:n])
	if strings.HasPrefix(t.Title, "OpenDive") {
		switch strings.ToLower(t.App) {
		case "msedge.exe", "chrome.exe", "firefox.exe", "brave.exe", "opera.exe", "vivaldi.exe":
			return t, staleWindow
		}
	}
	return t, nil
}
func lookupWindow(id string) (winTarget, error) {
	var h uintptr
	if _, e := fmt.Sscanf(id, "%x-", &h); e != nil || h == 0 {
		return winTarget{}, staleWindow
	}
	t, e := inspectWindow(h)
	if e != nil || t.ID != id {
		return winTarget{}, staleWindow
	}
	return t, nil
}

// Resolve once. Repeated enumeration must not retain a DLL reference per refresh.
var desktopAttribute = sync.OnceValue(func() *syscall.LazyProc {
	var path [512]uint16
	n, _, _ := winCore.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		return nil
	}
	attribute := syscall.NewLazyDLL(filepath.Join(syscall.UTF16ToString(path[:n]), "dwmapi.dll")).NewProc("DwmGetWindowAttribute")
	if attribute.Find() != nil {
		return nil
	}
	return attribute
})

func listWindows() ([]Window, error) {
	attribute := desktopAttribute()
	var result = []Window{}
	shell, _, _ := winUI.NewProc("GetShellWindow").Call()
	next := winUI.NewProc("GetWindow")
	seen := map[uintptr]bool{}
	h, _, _ := winUI.NewProc("GetTopWindow").Call(0)
	for h != 0 && !seen[h] && len(seen) < 4096 {
		seen[h] = true
		var cloaked uint32
		if attribute != nil {
			attribute.Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4)
		}
		if h != shell && cloaked == 0 {
			if t, e := inspectWindow(h); e == nil && t.pid != uint32(os.Getpid()) {
				result = append(result, t.Window)
			}
		}
		h, _, _ = next.Call(h, 2)
	}
	return result, nil
}

func openBuiltIn(name string) error {
	if !validOpenTarget(name) {
		return errors.New("application shortcut unavailable")
	}
	program, ok := builtInProgram[name]
	if !ok {
		return openDesktopItem(name)
	}
	var path [512]uint16
	n, _, _ := winCore.NewProc("GetWindowsDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		return errors.New("Windows directory unavailable")
	}
	c := exec.Command(filepath.Join(syscall.UTF16ToString(path[:n]), program))
	if e := c.Start(); e != nil {
		return e
	}
	return c.Process.Release()
}

// Keep PrintWindow in a disposable process. A blocked system call cannot
// be cancelled by abandoning a goroutine. Wait for exit before releasing the gate.
var captureSlot = make(chan struct{}, 1)

type frameRequest struct {
	Read      *readQuery
	Mask      []int
	ID        string
	Selection *Window
}

func init() {
	if len(os.Args) != 2 || os.Args[1] != "--render-selected-window" {
		return
	}
	initDesktop()
	var req frameRequest
	if json.NewDecoder(os.Stdin).Decode(&req) != nil {
		os.Exit(1)
	}
	ctx := context.Background()
	if req.Read != nil {
		ctx = context.WithValue(ctx, localTextKey{}, *req.Read)
	}
	if req.Selection != nil {
		ctx = context.WithValue(ctx, captureSelection{}, *req.Selection)
	}
	frame, err := renderWindow(context.WithValue(ctx, maskKey{}, req.Mask), req.ID)
	if err != nil {
		os.Exit(1)
	}
	if _, err = os.Stdout.Write(frame); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func capture(ctx context.Context, id string) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	req := frameRequest{ID: id}
	if q, ok := ctx.Value(localTextKey{}).(readQuery); ok {
		req.Read = &q
	}
	req.Mask, _ = ctx.Value(maskKey{}).([]int)
	if w, ok := ctx.Value(captureSelection{}).(Window); ok {
		req.Selection = &w
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return runFrame(ctx, exe, []string{"--render-selected-window"}, data)
}

func runFrame(ctx context.Context, exe string, args []string, data []byte) ([]byte, error) {
	select {
	case captureSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(500 * time.Millisecond):
		return nil, errors.New("capture recovering — retry the selected window or use local commands")
	}
	defer func() { <-captureSlot }()
	worker, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(worker, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Stdin = bytes.NewReader(data)
	frame, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if worker.Err() != nil {
		return nil, errors.New("capture timed out and reset — select another window or use local commands")
	}
	if err != nil || len(frame) == 0 {
		return nil, staleWindow
	}
	return frame, nil
}

type dibHeader struct {
	size          uint32
	width, height int32
	planes, bpp   uint16
	reserved      [6]uint32
}

func renderWindow(ctx context.Context, id string) ([]byte, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t, e := lookupWindow(id)
	if e != nil {
		return nil, e
	}
	if err := checkSelection(ctx, t.Window); err != nil {
		return nil, err
	}
	if t.Width > 16384 || t.Height > 16384 || t.Width*t.Height > 24000000 {
		return nil, errors.New("resize the window before capture")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	fail := errors.New("cannot capture this window — try another window or a local command")
	dc, _, _ := winUI.NewProc("GetWindowDC").Call(t.handle)
	if dc == 0 {
		return nil, fail
	}
	defer winUI.NewProc("ReleaseDC").Call(t.handle, dc)
	mem, _, _ := winGDI.NewProc("CreateCompatibleDC").Call(dc)
	if mem == 0 {
		return nil, fail
	}
	defer winGDI.NewProc("DeleteDC").Call(mem)
	w, h := uintptr(t.Width), uintptr(t.Height)
	bmp, _, _ := winGDI.NewProc("CreateCompatibleBitmap").Call(dc, w, h)
	if bmp == 0 {
		return nil, fail
	}
	defer winGDI.NewProc("DeleteObject").Call(bmp)
	selectObj := winGDI.NewProc("SelectObject")
	old, _, _ := selectObj.Call(mem, bmp)
	if old == 0 {
		return nil, fail
	}
	winGDI.NewProc("PatBlt").Call(mem, 0, 0, w, h, 0x42)
	ok, _, _ := winUI.NewProc("PrintWindow").Call(t.handle, mem, 2)
	selectObj.Call(mem, old)
	if ok == 0 {
		return nil, fail
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	current, e := lookupWindow(id)
	if e != nil {
		return nil, e
	}
	if err := checkSelection(ctx, current.Window); err != nil {
		return nil, err
	}
	hdr := dibHeader{size: 40, width: int32(w), height: -int32(h), planes: 1, bpp: 32}
	raw := make([]byte, w*h*4)
	rows, _, _ := winGDI.NewProc("GetDIBits").Call(mem, bmp, 0, h, uintptr(unsafe.Pointer(&raw[0])), uintptr(unsafe.Pointer(&hdr)), 0)
	if rows != h {
		return nil, fail
	}
	longest := max(t.Width, t.Height, 1440)
	width, height := max(1, t.Width*1440/longest), max(1, t.Height*1440/longest)
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	varied := false
	for y := 0; y < height; y++ {
		src := y * t.Height / height * t.Width
		for x := 0; x < width; x++ {
			i := 4 * (src + x*t.Width/width)
			j := 4 * (y*width + x)
			img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = raw[i+2], raw[i+1], raw[i], 255
			if raw[i] != raw[0] || raw[i+1] != raw[1] || raw[i+2] != raw[2] {
				varied = true
			}
		}
	}
	if !varied {
		return nil, fail
	}
	if mask, enabled := ctx.Value(maskKey{}).([]int); enabled {
		if q, ok := ctx.Value(localTextKey{}).(readQuery); ok {
			if err := maskRegions(img, mask, nil); err != nil {
				return nil, err
			}
			out, err := readLocalLines(ctx, img, q)
			if err != nil {
				return nil, err
			}
			fresh, err := lookupWindow(id)
			if err != nil || fresh.Window != t.Window || fresh.area != t.area {
				return nil, staleWindow
			}
			return json.Marshal(out)
		}
		if err := protectImage(ctx, img, mask); err != nil {
			return nil, err
		}
		fresh, err := lookupWindow(id)
		if err != nil || fresh.Window != t.Window || fresh.area != t.area {
			return nil, staleWindow
		}
	}
	var out bytes.Buffer
	if e := jpeg.Encode(&out, img, &jpeg.Options{Quality: 87}); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
