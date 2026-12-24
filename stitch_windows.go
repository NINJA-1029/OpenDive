package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed frontend/bundle/island.js
var islandJS string

//go:embed frontend/bundle/island.css
var islandCSS string

type islandPane struct {
	h            uintptr
	web          *edge.Chromium
	anchor, grab winPoint
	rect         winRect
	drag         bool
	snapX, snapY int
	paneSize
	pinned   bool
	diameter uintptr
}

func (p *islandPane) layout(pin bool) {
	mon, _, _ := islandMonitorAt.Call(p.anchor.pair(), 2)
	var info struct {
		size          uint32
		monitor, work [4]int32
		flags         uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := islandWorkArea.Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return
	}
	var dpi, yDpi int32
	if islandMonitorDPI.Find() == nil {
		islandMonitorDPI.Call(mon, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&yDpi)))
	}
	scale := func(x float64) int32 { return int32(math.Round(x * float64(max(dpi, 96)) / 96)) }
	r := info.work
	w, h := min(scale(p.width), r[2]-r[0]), min(scale(p.height), r[3]-r[1])
	x, y := p.anchor.x-w/2, p.anchor.y
	if p.drag {
		p.snapX, p.snapY = 0, 0
		if x <= r[0]+scale(16) {
			p.snapX = -1
		} else if x+w >= r[2]-scale(16) {
			p.snapX = 1
		}
		if y <= r[1]+scale(16) {
			p.snapY = -1
		} else if y+h >= r[3]-scale(16) {
			p.snapY = 1
		}
	}
	switch p.snapX {
	case -1:
		x = r[0]
	case 1:
		x = r[2] - w
	case 2:
		x = (r[2] + r[0] - w) / 2
	}
	switch p.snapY {
	case -1:
		y = r[1] + scale(10)
	case 1:
		y = r[3] - h
	}
	x = max(r[0], min(x, r[2]-w))
	y = max(r[1], min(y, r[3]-h))
	rect := winRect{x, y, x + w, y + h}
	d := uintptr(min(w, h, scale(p.radius*2)))
	if p.rect == rect && p.pinned == pin && p.diameter == d {
		return
	}
	sameSize := p.rect.right-p.rect.left == w && p.rect.bottom-p.rect.top == h
	samePin := p.pinned == pin
	p.rect, p.pinned = rect, pin
	after := ^uintptr(0)
	flags := uintptr(0x10)
	if samePin {
		flags |= 4
	} // SWP_NOZORDER
	if !pin {
		after = ^uintptr(1)
	}
	winUI.NewProc("SetWindowPos").Call(p.h, after, uintptr(x), uintptr(y), uintptr(w), uintptr(h), flags)
	if sameSize && p.diameter == d {
		return
	}
	region, _, _ := winGDI.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(w+1), uintptr(h+1), d, d)
	if region != 0 {
		if ok, _, _ := winUI.NewProc("SetWindowRgn").Call(p.h, region, 0); ok == 0 {
			winGDI.NewProc("DeleteObject").Call(region)
		} else {
			p.diameter = d
		}
	}
	if !sameSize {
		p.web.Resize()
	}
}

func (p *islandPane) emit(data any) {
	b, err := json.Marshal(data)
	if err == nil {
		p.web.Eval("if(location.href==='about:blank'){window.islandReceive?.(" + string(b) + ")}")
	}
}

// Run the COM apartment and all WebView calls on one UI thread. Backend work
// leaves this thread so that native Escape and Stop stay available.
func (i *islandHost) stitch(ctx context.Context, s *service) bool {
	if version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || version == "" {
		return false
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		return false
	}
	defer windows.CoUninitialize()
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x80, uintptr(unsafe.Pointer(trayString("STATIC"))), uintptr(unsafe.Pointer(trayString("OpenDive Island"))), 0x82000100, 0, 0, 180, 44, 0, 0, 0, 0)
	if h == 0 {
		return false
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	web := edge.NewChromium()
	defer runtime.KeepAlive(web)
	broken := false
	web.SetErrorCallback(func(error) { broken = true })
	web.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		uri, err := sender.GetSource()
		if err != nil || uri != "about:blank" {
			broken = true
		}
	}
	web.ProcessFailedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2ProcessFailedEventArgs) { broken = true }
	key := secret()
	inbox := make(chan islandMessage, 64)
	var size islandMessage
	var urgent islandMessage
	web.MessageCallback = func(raw string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		src, err := args.GetSource()
		if err != nil || src != "about:blank" {
			return
		}
		if m, ok := decodeIsland(raw, key); ok {
			if m.Op == "size" {
				size = m
				return
			}
			if m.Op == "stop" {
				urgent = m
				return
			}
			select {
			case inbox <- m:
			default:
				broken = true
			}
		}
	}
	if !web.Embed(h) || broken {
		return false
	}
	defer web.ShuttingDown()
	web.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	settings, err := web.GetSettings()
	if err != nil {
		return false
	}
	settings.PutAreDefaultContextMenusEnabled(false)
	settings.PutAreDevToolsEnabled(false)
	settings.PutIsZoomControlEnabled(false)
	web.SetBackgroundColour(0, 0, 0, 0)
	if web.Show() != nil {
		return false
	}
	if c := web.GetController().GetICoreWebView2Controller3(); c != nil {
		c.PutShouldDetectMonitorScaleChanges(true)
	}
	dark := int32(1)
	dwm := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	if dwm.Find() == nil {
		dwm.Call(h, 20, uintptr(unsafe.Pointer(&dark)), 4)
	}
	p := islandPane{h: h, web: web, paneSize: paneSize{180, 44, 22}, snapX: 2, snapY: -1}
	morph := paneMotion{to: p.paneSize}
	p.anchor, _ = winCursor()
	p.layout(s.pinned.Load())
	doc := `<!doctype html><meta charset=utf-8><meta http-equiv="Content-Security-Policy" content="default-src 'none';script-src 'nonce-` + key + `';style-src 'unsafe-inline';font-src data:;img-src data:;base-uri 'none';form-action 'none'"><style>` + islandCSS + `</style><div id=root></div><script nonce="` + key + `">` + islandJS + `</script>`
	web.NavigateToString(doc)
	i.bar.Store(h)
	defer i.bar.Store(0)
	defer registerIslandKeys()()
	defer i.ready.Store(false)
	defer s.islandLive.Store(false)
	ready, hidden, visible := false, false, false
	deadline := time.Now().Add(10 * time.Second)
	type placement struct {
		at   winPoint
		x, y int
	}
	remembered := map[uintptr]placement{}
	monitor := func(pt winPoint) uintptr { m, _, _ := islandMonitorAt.Call(pt.pair(), 2); return m }
	var next time.Time
	type message struct {
		window  uintptr
		kind    uint32
		w, l    uintptr
		time    uint32
		pt      winPoint
		private uint32
	}
	var msg message
	peek := winUI.NewProc("PeekMessageW")
	translate := winUI.NewProc("TranslateMessage")
	dispatch := winUI.NewProc("DispatchMessageW")
	show := winUI.NewProc("ShowWindow")
	// Wake immediately for WebView input. Sample only the newest geometry
	// at the next frame deadline, even when pointer messages arrive in bursts.
	wait := winUI.NewProc("MsgWaitForMultipleObjectsEx")
	var frameDue time.Time
	replies := make(chan map[string]any, 16)
	var target uintptr
	front := func() uintptr { v, _, _ := getFront.Call(); return v }
	focus := func() {
		if front() != h {
			target = front()
		}
		winUI.NewProc("SetForegroundWindow").Call(h)
		web.GetController().MoveFocus(0)
	}
	restore := func() {
		if target != 0 && front() == h {
			winUI.NewProc("SetForegroundWindow").Call(target)
		}
		target = 0
	}
	for ctx.Err() == nil {
		delay := max(time.Duration(0), time.Until(frameDue))
		if delay > 0 {
			ms := uintptr((delay + time.Millisecond - 1) / time.Millisecond)
			result, _, _ := wait.Call(0, 0, ms, 0x04ff, 0x0004) // QS_ALLINPUT, MWMO_INPUTAVAILABLE
			if uint32(result) == 0xffffffff {
				time.Sleep(delay)
			}
		}
		for n := 0; n < 128; n++ {
			if ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); ok == 0 {
				break
			}
			if msg.kind == 0x312 {
				switch islandKey(msg.w) {
				case "type":
					hidden = false
					p.anchor, _ = winCursor()
					p.snapX, p.snapY = 0, 0
					show.Call(h, 8)
					focus()
					p.emit(map[string]any{"open": true})
				case "open":
					go s.trayAction("open")
				case "hide":
					hidden = !hidden
				case "pin":
					s.pinned.Store(!s.pinned.Load())
				case "dock":
					p.anchor, _ = winCursor()
					p.snapX, p.snapY = 2, -1
					hidden = false
				}
				continue
			}
			translate.Call(uintptr(unsafe.Pointer(&msg)))
			dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
		now := time.Now()
		if broken || !ready && now.After(deadline) {
			s.stop(true)
			return false
		}
		if s.locked.Load() {
			target = 0
		}
		if front() != h && !s.locked.Load() {
			target = front()
		}
		if size.Op != "" {
			morph.target(now, size)
			frameDue = now
			size = islandMessage{}
		}
		if now.Before(frameDue) && urgent.Op == "" && len(inbox) == 0 && !broken && !p.drag {
			continue
		}
		p.paneSize = morph.at(now)
		interval := 16 * time.Millisecond
		if now.Before(morph.start.Add(morph.duration)) || p.drag {
			interval = 8 * time.Millisecond
		}
		frameDue = now.Add(interval)
		m := urgent
		urgent = islandMessage{}
		if m.Op == "" {
			select {
			case m = <-inbox:
			default:
			}
		}
		if m.Op != "" {
			switch m.Op {
			case "ready":
				ready = true
				i.ready.Store(true)
				s.islandLive.Store(true)
				next = time.Time{}

			case "drag":
				cursor, _ := winCursor()
				p.grab = winPoint{cursor.x - (p.rect.left+p.rect.right)/2, cursor.y - p.rect.top}
				p.drag = true
			case "focus":
				if !s.locked.Load() {
					focus()
				}
			case "blur":
				restore()
			case "dashboard":
				go s.trayAction("open")
			case "device":
				if !s.locked.Load() && !s.assistant.status().Active && trayUserDesktop() {
					p.emit(map[string]any{"device": pickOverlayMic(h)})
				}
			default:
				if m.Op == "advance" && m.Ticket != "" {
					// Move the overlay before dispatch when it would cover a reviewed point.
					s.app.mu.Lock()
					pending := s.app.pending
					var id string
					var a Action
					if pending != nil && pending.ticket == m.Ticket && pending.phase == "approve" {
						id, a = pending.ID, pending.next
					}
					s.app.mu.Unlock()
					switch a.Kind {
					case "click", "double", "right", "drag", "scroll", "move":
						if t, err := lookupWindow(id); err == nil {
							point := t.point(a.X, a.Y)
							if point.x >= p.rect.left && point.x <= p.rect.right && point.y >= p.rect.top && point.y <= p.rect.bottom {
								p.anchor = point
								p.snapX = 2
								p.snapY = 1
								p.layout(s.pinned.Load())
								if point.y >= p.rect.top && point.y <= p.rect.bottom {
									p.snapY = -1
								}
								p.layout(s.pinned.Load())
							}
						}
					}
				}
				if _, read := parseRead(m.Goal); read || m.Op == "advance" || m.Op == "mic" || (m.Op == "start" && m.ID == "primary") {
					restore()
				}
				go func(m islandMessage) {
					child, cancel := context.WithTimeout(ctx, 95*time.Second)
					defer cancel()
					value, err := s.islandCall(child, m)
					epoch := m.Epoch
					if m.Op == "access" || m.Op == "stop" {
						epoch = s.stopEpoch.Load()
					}
					result := map[string]any{"seq": m.Seq, "value": value, "epoch": epoch}
					if err != nil {
						result["error"] = err.Error()
					}
					select {
					case replies <- result:
					case <-ctx.Done():
					}
				}(m)
			}
		}
		if !ready {
			continue
		}
		select {
		case data := <-replies:
			if data["epoch"] != s.stopEpoch.Load() || s.locked.Load() {
				data["value"] = nil
				data["error"] = "Session ended"
			}
			p.emit(data)
			next = time.Time{}
		default:
		}
		if s.revealBar.Swap(false) {
			p.anchor, _ = winCursor()
			p.snapX, p.snapY = 2, -1
			if pos, ok := remembered[monitor(p.anchor)]; ok {
				p.anchor, p.snapX, p.snapY = pos.at, pos.x, pos.y
			}
			hidden = false
			s.pinned.Store(true)
		}
		if p.drag {
			p.drag = downNow(1)
			if !p.drag {
				remembered[monitor(p.anchor)] = placement{p.anchor, p.snapX, p.snapY}
			}
			if pt, err := winCursor(); err == nil {
				p.anchor = winPoint{pt.x - p.grab.x, pt.y - p.grab.y}
			}
		}
		p.layout(s.pinned.Load())
		if !now.Before(next) {
			status := s.islandSnapshot()
			next = now.Add(240 * time.Millisecond)
			if status["mic"] == true {
				next = now.Add(64 * time.Millisecond)
			}
			if status["mic"] == true || s.stream.Status().Active {
				hidden = false
			}
			want := !hidden && !s.locked.Load()
			if want != visible {
				if want {
					show.Call(h, 8)
				} else {
					show.Call(h, 0)
				}
				visible = want
			}
			if s.locked.Load() {
				status = map[string]any{"locked": true, "epoch": s.stopEpoch.Load()}
			}
			p.emit(map[string]any{"status": status})
		}
	}
	return true
}
