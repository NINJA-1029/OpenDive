package main

import (
	"strings"
	"syscall"
	"unsafe"
)

const barBG = 0x000000

// Draw the drag handle and microphone at native DPI. Keep a standard button
// underneath the icon so keyboard and screen-reader activation still work.
func drawBarPart(h uintptr, mic, active bool, meter *waveMeter) {
	var paint struct {
		dc              uintptr
		erase           int32
		rect            winRect
		restore, update int32
		reserved        [32]byte
	}
	dc, _, _ := winUI.NewProc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&paint)))
	if dc == 0 {
		return
	}
	defer winUI.NewProc("EndPaint").Call(h, uintptr(unsafe.Pointer(&paint)))
	var r winRect
	winUI.NewProc("GetClientRect").Call(h, uintptr(unsafe.Pointer(&r)))
	stock := winGDI.NewProc("GetStockObject")
	brush, _, _ := stock.Call(18)
	null, _, _ := stock.Call(8)
	selectObj := winGDI.NewProc("SelectObject")
	selectObj.Call(dc, brush)
	selectObj.Call(dc, null)
	color := winGDI.NewProc("SetDCBrushColor")
	color.Call(dc, barBG)
	if !mic {
		winUI.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&r)), brush)
		color.Call(dc, 0xf9f9f9)
		p := [7]winPoint{{16, 12}, {36, 24}, {27, 26}, {31, 35}, {27, 37}, {23, 28}, {17, 34}}
		for i := range p {
			p[i].x = p[i].x * r.bottom / 48
			p[i].y = p[i].y * r.bottom / 48
		}
		winGDI.NewProc("Polygon").Call(dc, uintptr(unsafe.Pointer(&p[0])), 7)
		return
	}
	w, height := int(r.right), int(r.bottom)
	if w <= 0 || height <= 0 || w > 4096 || height > 1024 {
		return
	}
	pixels := make([]uint32, w*height)
	for y := 0; y < height; y++ {
		for x := 0; x < w; x++ {
			if meter != nil {
				pixels[y*w+x] = meter.pixel(x, y, w, height)
			} else {
				scale := float64(height) / 40
				pixels[y*w+x] = micPixel((float64(x)+.5-float64(w)/2)/scale, (float64(y)+.5-float64(height)/2)/scale, scale, active)
			}
		}
	}
	// Top-down 32-bit BI_RGB bitmap, copied as one frame.
	header := [11]int32{40, int32(w), -int32(height), 32<<16 | 1}
	winGDI.NewProc("SetDIBitsToDevice").Call(dc, 0, 0, uintptr(w), uintptr(height), 0, 0, 0, uintptr(height), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&header[0])), 0)
	if f, _, _ := winUI.NewProc("GetFocus").Call(); f == h {
		winUI.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&r)))
	}
}

func stylePart(h uintptr, active *bool, meter *waveMeter) func() {
	set := winUI.NewProc("SetWindowLongPtrW")
	var old uintptr
	callback := syscall.NewCallback(func(window, msg, w, l uintptr) uintptr {
		if meter == nil || *active {
			switch msg {
			case 15:
				drawBarPart(window, true, *active, meter)
				return 0
			case 20:
				return 1
			}
		}
		result, _, _ := winUI.NewProc("CallWindowProcW").Call(old, window, msg, w, l)
		return result
	})
	old, _, _ = set.Call(h, ^uintptr(3), callback)
	return func() {
		if old != 0 {
			set.Call(h, ^uintptr(3), old)
		}
	}
}

// The chooser is only invoked by a mic click or a typed submission. Speech
// events and model output cannot reach it. Cancel leaves every grant alone.
func (s *service) chooseLocal(h uintptr, mic bool, epoch uint64) bool {
	g := s.access.read()
	if mic && g.Mic || !mic && g.Input {
		return true
	}
	if s.access == nil || s.access.paused.Load() || s.locked.Load() || !trayUserDesktop() {
		return false
	}
	menu, _, _ := winUI.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return false
	}
	defer winUI.NewProc("DestroyMenu").Call(menu)
	add := func(id uintptr, text string) {
		winUI.NewProc("AppendMenuW").Call(menu, 0, id, uintptr(unsafe.Pointer(trayString(text))))
	}
	if mic {
		if !g.Input {
			add(1, "Allow mic + local commands (30 min)")
		}
		text := "Allow microphone only (30 min)"
		if g.Input {
			text = "Allow mic for current commands"
		}
		add(2, text)
	} else {
		add(3, "Allow local commands across apps (30 min)")
	}
	add(4, "Cancel")
	var r winRect
	getBounds.Call(h, uintptr(unsafe.Pointer(&r)))
	id, _, _ := winUI.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(r.left), uintptr(r.bottom), 0, h, 0)
	if id < 1 || id > 3 || !trayUserDesktop() {
		return false
	}
	return s.allowLocal(mic, id != 2, epoch)
}

// Enumeration does not start audio. A named pick is never silently rebound to
// another device on unplug, and an ambiguous WinMM name cannot be selected.
func pickOverlayMic(h uintptr) string {
	api, err := audioAPI()
	if err != nil {
		return "Windows audio unavailable"
	}
	defer syscall.FreeLibrary(syscall.Handle(api.Handle()))
	names := inputs(api)
	menu, _, _ := winUI.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return "Cannot list inputs"
	}
	defer winUI.NewProc("DestroyMenu").Call(menu)
	p := choices()
	add := func(n int, label, value string) {
		var flags uintptr
		if p.Mic == value {
			flags = 8
		}
		if _, err := inputID(names, value); err != nil {
			flags |= 3
		}
		winUI.NewProc("AppendMenuW").Call(menu, flags, uintptr(n), uintptr(unsafe.Pointer(trayString(strings.ReplaceAll(label, "&", "&&")))))
	}
	add(1, "Windows default microphone", "")
	for n, name := range names {
		if name != "" {
			add(n+2, name, name)
		}
	}
	var r winRect
	getBounds.Call(h, uintptr(unsafe.Pointer(&r)))
	id, _, _ := winUI.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(r.left), uintptr(r.bottom), 0, h, 0)
	if id == 0 || id > uintptr(len(names)+1) {
		return ""
	}
	p.Mic = ""
	if id > 1 {
		p.Mic = names[id-2]
	}
	selectedSpeech.Store(&p)
	return "Input set · click mic to listen"
}
