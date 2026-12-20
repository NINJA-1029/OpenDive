package main

import (
	"context"
	"errors"
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// The browser owns the full interface. This native, non-activating window
// stays responsive even when Chromium suspends timers on a minimized page.
type islandHost struct {
	host  atomic.Uintptr
	ready atomic.Bool
}

var islandUnavailable = errors.New("open the Windows app window to use the floating island")

func islandTitle(h uintptr) string {
	var buf [180]uint16
	winUI.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:])
}
func (i *islandHost) alive() bool {
	h := i.host.Load()
	return h != 0 && strings.HasPrefix(islandTitle(h), "OpenDive")
}
func (i *islandHost) bind(tag string) error {
	if !i.ready.Load() || len(tag) != 16 {
		return islandUnavailable
	}
	h, _, _ := getFront.Call()
	if h == 0 || !strings.HasPrefix(islandTitle(h), "OpenDive "+tag) {
		return islandUnavailable
	}
	i.host.Store(h)
	return nil
}
func (i *islandHost) minimize(tag string) error {
	if err := i.bind(tag); err != nil {
		return err
	}
	h := i.host.Load()
	winUI.NewProc("ShowWindowAsync").Call(h, 6)
	return nil
}
func (i *islandHost) restore() {
	if i.alive() {
		h := i.host.Load()
		winUI.NewProc("ShowWindowAsync").Call(h, 9)
		winUI.NewProc("SetForegroundWindow").Call(h)
	}
}

var (
	islandMonitorAt  = winUI.NewProc("MonitorFromPoint")
	islandWorkArea   = winUI.NewProc("GetMonitorInfoW")
	islandMonitorDPI = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
)

type islandLayout struct {
	origin, size winPoint
}

// Query the destination monitor before moving. GetDpiForWindow alone still
// describes the old monitor on the first frame across a display boundary.
func placeIsland(point, offset winPoint, centered bool) (islandLayout, bool) {
	monitor, _, _ := islandMonitorAt.Call(point.pair(), 2) // MONITOR_DEFAULTTONEAREST
	var info struct {
		size          uint32
		monitor, work [4]int32
		flags         uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := islandWorkArea.Call(monitor, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return islandLayout{}, false
	}
	var dpi, vertical int32
	if islandMonitorDPI.Find() == nil {
		islandMonitorDPI.Call(monitor, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&vertical)))
	}
	x, y, w, h := islandBounds(info.work, dpi, point.x-offset.x, point.y-offset.y, centered)
	return islandLayout{winPoint{x, y}, winPoint{w, h}}, h >= 4
}

func (i *islandHost) run(ctx context.Context, s *service) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// STATIC with SS_NOTIFY receives client mouse events without taking focus.
	class, _ := syscall.UTF16PtrFromString("STATIC")
	style := uintptr(0x08000000 | 0x80000 | 0x80 | 8)
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(style, uintptr(unsafe.Pointer(class)), 0, 0x80000100, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		return
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	i.ready.Store(true)
	defer i.ready.Store(false)
	visible, centered, pressed, dragged := false, true, false, false
	var layout islandLayout
	var anchor, grab, grabSize winPoint
	var nextCheck time.Time
	var reduced bool
	var unregister func()
	defer func() {
		if unregister != nil {
			unregister()
		}
	}()
	previous := ""
	const normal = 80 * time.Millisecond
	tick := time.NewTicker(normal)
	defer tick.Stop()
	peek := winUI.NewProc("PeekMessageW")
	dispatch := winUI.NewProc("DispatchMessageW")
	show := winUI.NewProc("ShowWindow")
	open := func() { go s.trayAction("open") }
	dock := func() {
		if point, err := winCursor(); err == nil {
			centered, anchor = true, point
			nextCheck = time.Time{}
		}
	}
	type message struct {
		window  uintptr
		kind    uint32
		w, l    uintptr
		time    uint32
		pt      winPoint
		private uint32
	}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			var m message
			moving := false
			for {
				ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
				if ok == 0 {
					break
				}
				switch m.kind {
				case 0x312: // WM_HOTKEY
					switch islandKey(m.w) {
					case "open":
						open()
					case "dock":
						dock()
					}
				case 0x201: // WM_LBUTTONDOWN
					x, y := int32(int16(m.l)), int32(int16(m.l>>16))
					if islandStopHit(x, y, layout.size.x, layout.size.y) {
						s.stop(true)
					} else {
						pressed, dragged, grab = true, false, winPoint{x, y}
						grabSize = layout.size
						tick.Reset(16 * time.Millisecond)
					}
				case 0x202: // WM_LBUTTONUP
					if pressed {
						if !dragged && unmovedIsland(m.pt, layout.origin, grab) {
							open()
						} else {
							centered, moving, anchor = false, true, m.pt
						}
					}
					pressed = false
					tick.Reset(normal)
				case 0x205:
					s.stop(true)
				case 0x208: // middle-click docks at the top of this monitor
					dock()
				default:
					dispatch.Call(uintptr(unsafe.Pointer(&m)))
				}
			}
			state := s.assistant.status()
			front, _, _ := getFront.Call()
			if !state.Active || (front != 0 && front == i.host.Load()) {
				if visible {
					show.Call(h, 0)
					unregister()
					unregister = nil
					if !state.Active {
						i.restore()
					}
					visible, pressed = false, false
					tick.Reset(normal)
					previous = ""
				}
				continue
			}
			// A nonactivating window cannot keep mouse capture outside its
			// bounds. Follow the pointer only during a drag begun on the island.
			if pressed {
				if p, err := winCursor(); err == nil && (dragged || !unmovedIsland(p, layout.origin, grab)) {
					dragged, moving, centered, anchor = true, true, false, p
				}
				if !downNow(1) {
					pressed = false
					tick.Reset(normal)
				}
			}
			redraw := false
			if !visible || !now.Before(nextCheck) || moving {
				if !now.Before(nextCheck) || !visible {
					nextCheck = now.Add(500 * time.Millisecond)
					motionOff := islandReducedMotion()
					redraw = reduced != motionOff
					reduced = motionOff
				}
				offset := grab
				if !moving {
					offset = winPoint{layout.size.x / 2, layout.size.y / 2}
				}
				if next, ok := placeIsland(anchor, offset, centered); ok {
					// Preserve the relative grab point across DPI boundaries.
					if moving && next.size != grabSize && grabSize.x > 0 && grabSize.y > 0 {
						grab = winPoint{grab.x * next.size.x / grabSize.x, grab.y * next.size.y / grabSize.y}
						grabSize = next.size
						if scaled, ok := placeIsland(anchor, grab, false); ok {
							next = scaled
						}
					}
					redraw = redraw || layout != next
					layout = next
					// Keep an anchor inside the work area even when the pointer
					// releases outside the island and no button-up arrives.
					anchor = winPoint{layout.origin.x + layout.size.x/2, layout.origin.y + layout.size.y/2}
				}
			}
			animated := islandAnimated(state.Phase, reduced)
			key := state.Phase + "/" + state.Vendor
			if previous == key && !animated && !redraw {
				continue
			}
			if previous != key {
				setIslandName(h, islandAccessibleName(state.Phase, state.Vendor))
			}
			if reduced {
				now = time.Time{}
			}
			if layout.size.y == 0 || paintIsland(h, layout.origin, layout.size, state.Phase, state.Vendor, now) != nil {
				i.ready.Store(false)
				s.stop(true)
				i.restore()
				return
			}
			previous = key
			if !visible {
				show.Call(h, 8)
				unregister = registerIslandKeys()
				visible = true
			}
		}
	}
}

func unmovedIsland(point, origin, grab winPoint) bool {
	dx, dy := point.x-origin.x-grab.x, point.y-origin.y-grab.y
	return dx > -4 && dx < 4 && dy > -4 && dy < 4
}

// Use the running session's provider, never an editable setting or endpoint.
// Only fixed text belongs on a surface visible over other apps.
func islandDestination(vendor string) string {
	var destination string
	switch vendor {
	case "offline", "":
		return "Commands only"
	case "local":
		destination = "Local server"
	case "openai", "responses":
		destination = "OpenAI"
	case "codex":
		destination = "Codex CLI"
	case "anthropic":
		destination = "Anthropic"
	case "gemini":
		destination = "Gemini"
	case "openrouter":
		destination = "OpenRouter"
	default:
		return "Check settings"
	}
	return "OpenDive → " + destination
}

// Draw offscreen, then commit one color-keyed, translucent frame. Only the
// animated states repaint. Outside the capsule the desktop receives clicks.
func paintIsland(h uintptr, origin, size winPoint, phase, vendor string, now time.Time) error {
	screen, _, _ := winUI.NewProc("GetDC").Call(0)
	if screen == 0 {
		return islandUnavailable
	}
	defer winUI.NewProc("ReleaseDC").Call(0, screen)
	dc, _, _ := winGDI.NewProc("CreateCompatibleDC").Call(screen)
	if dc == 0 {
		return islandUnavailable
	}
	defer winGDI.NewProc("DeleteDC").Call(dc)
	w, hgt := uintptr(size.x), uintptr(size.y)
	bmp, _, _ := winGDI.NewProc("CreateCompatibleBitmap").Call(screen, w, hgt)
	if bmp == 0 {
		return islandUnavailable
	}
	sel := winGDI.NewProc("SelectObject")
	del := winGDI.NewProc("DeleteObject")
	defer del.Call(bmp)
	old, _, _ := sel.Call(dc, bmp)
	defer sel.Call(dc, old)
	winGDI.NewProc("PatBlt").Call(dc, 0, 0, w, hgt, 0x42)
	stock := winGDI.NewProc("GetStockObject")
	brush, _, _ := stock.Call(18) // DC_BRUSH
	pen, _, _ := stock.Call(8)    // NULL_PEN
	sel.Call(dc, brush)
	sel.Call(dc, pen)
	color := winGDI.NewProc("SetDCBrushColor")
	rect := winGDI.NewProc("RoundRect")
	px := func(n int) uintptr { return uintptr(n) * hgt / 46 }
	color.Call(dc, 0x514638)
	rect.Call(dc, 0, 0, w, hgt, hgt, hgt)
	color.Call(dc, 0x17110e)
	rect.Call(dc, 1, 1, w-1, hgt-1, hgt-2, hgt-2)
	tint := uintptr(0xc8f672)
	if phase == "Thinking" || phase == "Starting" {
		tint = 0xffb593
	}
	if phase == "Speaking" {
		tint = 0xffd97d
	}
	color.Call(dc, tint)
	for j, n := range []int{4, 8, 13, 6, 10, 5, 3} {
		if islandAnimated(phase, now.IsZero()) {
			n = 3 + int(10*math.Abs(math.Sin(float64(now.UnixMilli()%10000)*0.009+float64(j)*0.8)))
		}
		x := px(17 + j*5)
		rect.Call(dc, x, px(23-n), x+px(3), px(23+n), px(3), px(3))
	}
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	font, _, _ := winGDI.NewProc("CreateFontW").Call(^px(16)+1, 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
	if font == 0 {
		return islandUnavailable
	}
	defer del.Call(font)
	before, _, _ := sel.Call(dc, font)
	defer sel.Call(dc, before)
	winGDI.NewProc("SetBkMode").Call(dc, 1)
	winGDI.NewProc("SetTextColor").Call(dc, 0xfff7f1)
	draw := func(text string, top, bottom int) {
		label, _ := syscall.UTF16PtrFromString(text)
		area := winRect{int32(px(57)), int32(px(top)), int32(px(199)), int32(px(bottom))}
		winUI.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(label)), ^uintptr(0), uintptr(unsafe.Pointer(&area)), 0x8024)
	}

	draw(phase, 4, 25)
	small, _, _ := winGDI.NewProc("CreateFontW").Call(^px(12)+1, 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
	if small == 0 {
		return islandUnavailable
	}
	sel.Call(dc, small)
	winGDI.NewProc("SetTextColor").Call(dc, 0xc8f672)
	draw(islandDestination(vendor), 24, 41)
	sel.Call(dc, font)
	del.Call(small)

	color.Call(dc, 0x322339)
	rect.Call(dc, px(203), px(6), px(237), px(40), px(34), px(34))
	color.Call(dc, 0xae9aff)
	rect.Call(dc, px(215), px(18), px(225), px(28), px(3), px(3))
	var zero winPoint
	blend := [4]byte{0, 0, 241, 0}
	ok, _, _ := winUI.NewProc("UpdateLayeredWindow").Call(h, screen, uintptr(unsafe.Pointer(&origin)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&zero)), 0, uintptr(unsafe.Pointer(&blend[0])), 3)
	if ok == 0 {
		return islandUnavailable
	}
	return nil
}
