package main

import (
	"context"
	"errors"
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
	bar   atomic.Uintptr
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
	w = min(2*w, info.work[2]-info.work[0], (info.work[3]-info.work[1])*492/60)
	h = w * 60 / 492
	if centered {
		x = info.work[0] + (info.work[2]-info.work[0]-w)/2
	}
	x = max(info.work[0], min(x, info.work[2]-w))
	y = max(info.work[1], min(y, info.work[3]-h))
	return islandLayout{winPoint{x, y}, winPoint{w, h}}, h >= 4
}

// An edit is an explicit interruption. Keep a single turn owner, including
// while a provider response or an earlier desktop action is pending.
func (s *service) barEvent(e voiceEvent, epoch uint64, reply chan<- string) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.stopEpoch.Load() != epoch || s.locked.Load() || s.ctx.Err() != nil || (s.detached.Load() && !s.resident.Load()) {
		return
	}
	if s.barCancel != nil {
		s.barCancel()
		s.barCancel = nil
	}
	s.assistant.mu.Lock()
	v := s.assistant.current
	s.assistant.mu.Unlock()
	if v != nil {
		v.send(e)
		return
	}
	if e.kind != "typed" {
		return
	}
	q := barCommand(e.text)
	if q == "" || reply == nil {
		return
	}
	s.activity.mu.Lock()
	busy := s.activity.running != ""
	s.activity.mu.Unlock()
	if busy || s.hands.running() || s.stream.Status().Active {
		reply <- "Stop sharing or finish the current task first."
		return
	}
	// Typing while muted never starts capture or restores a model grant.
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	s.barCancel = cancel
	s.barActive.Add(1)
	s.wakeMonitor()
	v = &conversation{screen: s.localScreen, focus: s.island.voiceFocus, act: s.permittedInput}
	go func() {
		defer s.barActive.Add(-1)
		defer cancel()
		answer := v.respond(ctx, q, "", e.focus)
		if ctx.Err() == nil {
			reply <- answer
		}
	}()
}

func barTargetAlive(f voiceFocus) bool {
	t, err := inspectWindowFrame(f.window)
	return err == nil && t.thread == f.thread && t.pid == f.pid && t.processBorn == f.processBorn && t.owns(f.control)
}

// Native controls and registered hotkeys wake the thread immediately. Only
// Go-side state changes need a timeout when there is no window input.
func islandWaitMS(active bool) uintptr {
	if active {
		return 32
	}
	return 125
}

func (i *islandHost) run(ctx context.Context, s *service) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	create := func(parent uintptr, class, name string, style, ex uintptr) uintptr {
		h, _, _ := winUI.NewProc("CreateWindowExW").Call(ex, uintptr(unsafe.Pointer(trayString(class))), uintptr(unsafe.Pointer(trayString(name))), style, 0, 0, 1, 1, parent, 0, 0, 0)
		return h
	}
	// WS_EX_NOACTIVATE | LAYERED | TOOLWINDOW. Only beginEdit requests focus.
	h := create(0, "STATIC", "OpenDive", 0x82000104, 0x08080080)
	if h == 0 {
		return
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	i.bar.Store(h)
	defer i.bar.Store(0)
	label := create(h, "STATIC", "Command", 0x50000080, 0)
	edit := create(h, "EDIT", "", 0x50810080, 0)
	mic := create(h, "BUTTON", "Muted", 0x50012000, 0)
	stop := create(h, "BUTTON", "Stop", 0x50010000, 0)
	info := create(h, "STATIC", "", 0x50004080, 0)
	if label == 0 || edit == 0 || mic == 0 || stop == 0 || info == 0 {
		return
	}
	send := winUI.NewProc("SendMessageW")
	send.Call(edit, 0xc5, 512, 0)
	var oldProc uintptr
	var click uintptr
	// Use standard controls for keyboard navigation and native accessibility.
	proc := syscall.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
		switch msg {
		case 0x21:
			return 3 // MA_NOACTIVATE
		case 0x111:
			if w>>16 == 0 && (l == mic || l == stop) {
				click = l
				return 0
			}
		case 0x138, 0x133:
			winGDI.NewProc("SetTextColor").Call(w, 0xfff7ef)
			winGDI.NewProc("SetBkColor").Call(w, 0x271e19)
			winGDI.NewProc("SetDCBrushColor").Call(w, 0x271e19)
			brush, _, _ := winGDI.NewProc("GetStockObject").Call(18)
			return brush
		}
		r, _, _ := winUI.NewProc("CallWindowProcW").Call(oldProc, hwnd, msg, w, l)
		return r
	})
	setProc := winUI.NewProc("SetWindowLongPtrW")
	oldProc, _, _ = setProc.Call(h, ^uintptr(3), proc)
	if oldProc == 0 {
		return
	}
	defer setProc.Call(h, ^uintptr(3), oldProc)
	i.ready.Store(true)
	defer i.ready.Store(false)
	unregister := registerIslandKeys()
	defer unregister()
	var font uintptr
	defer func() {
		if font != 0 {
			winGDI.NewProc("DeleteObject").Call(font)
		}
	}()
	var layout islandLayout
	var anchor, grab winPoint
	centered, drag, editing := true, false, false
	var hidden, pinned, focusRequested bool
	var target voiceFocus
	var response chan string
	var until, nextCheck time.Time
	var summary, lastReply, lastMic, lastInfo string
	epoch := s.stopEpoch.Load()
	front := func() uintptr { f, _, _ := getFront.Call(); return f }
	beginEdit := func() {
		if editing || s.locked.Load() || !trayUserDesktop() {
			return
		}
		target = i.voiceFocus()
		if target.window == h || target.window == 0 {
			summary, until = "Focus an app first.", time.Now().Add(5*time.Second)
			return
		}
		winUI.NewProc("SetForegroundWindow").Call(h)
		if front() != h {
			return
		}
		editing = true
		response = nil
		s.barEvent(voiceEvent{kind: "edit"}, epoch, nil)
		winUI.NewProc("SetFocus").Call(edit)
	}
	endEdit := func(submit, restore bool) {
		if !editing {
			return
		}
		editing = false
		var buf [513]uint16
		winUI.NewProc("GetWindowTextW").Call(edit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		setIslandName(edit, "")
		send.Call(edit, 0xcd, 0, 0) // EM_EMPTYUNDOBUFFER
		e := voiceEvent{kind: "blur"}
		// Verify identity before requesting restoration. An HWND can be reused.
		if restore && front() == h && target.window != 0 && trayUserDesktop() && barTargetAlive(target) {
			winUI.NewProc("SetForegroundWindow").Call(target.window)
			// Cross-thread activation may complete after SetForegroundWindow
			// returns. Never retry activation or follow a different app.
			for attempt := 0; submit && attempt < 8 && front() == target.window && !target.matches(i.voiceFocus()); attempt++ {
				time.Sleep(10 * time.Millisecond)
			}
			if submit && target.matches(i.voiceFocus()) {
				e = voiceEvent{kind: "typed", focus: target, text: syscall.UTF16ToString(buf[:])}
			}
		}
		if submit && e.kind != "typed" {
			summary, until = "Target changed. Try again.", time.Now().Add(5*time.Second)
		}
		target = voiceFocus{}
		response = nil
		if _, addressed := wakeCommand(e.text); e.kind == "typed" && !addressed && modelQuestion(barCommand(e.text)) != "" && s.assistant.status().Active {
			// Model consent covers addressed requests only.
			e = voiceEvent{kind: "blur"}
			summary, until = "Start a question with OpenDive.", time.Now().Add(6*time.Second)
		}
		if e.kind == "typed" && !s.assistant.status().Active {
			response = make(chan string, 1)
			until = time.Now().Add(10 * time.Second)
		}
		s.barEvent(e, epoch, response)
	}
	type message struct {
		window  uintptr
		kind    uint32
		w, l    uintptr
		time    uint32
		pt      winPoint
		private uint32
	}
	peek := winUI.NewProc("PeekMessageW")
	translate := winUI.NewProc("TranslateMessage")
	dispatch := winUI.NewProc("DispatchMessageW")
	show := winUI.NewProc("ShowWindow")
	wait := winUI.NewProc("MsgWaitForMultipleObjectsEx")
	// Post WM_NULL on cancellation, including when cancellation races entry
	// into the wait. Join the callback before the HWND can be destroyed.
	posted := make(chan struct{})
	stopWake := context.AfterFunc(ctx, func() {
		defer close(posted)
		winUI.NewProc("PostMessageW").Call(h, 0, 0, 0)
	})
	defer func() {
		if !stopWake() {
			<-posted
		}
	}()
	visible, active := false, false
	for ctx.Err() == nil {
		// QS_ALLINPUT | MWMO_INPUTAVAILABLE (include already-seen messages).
		result, _, _ := wait.Call(0, 0, islandWaitMS(active), 0x04ff, 0x0004)
		if uint32(result) == 0xffffffff {
			// Avoid a busy loop if the OS rejects the wait.
			select {
			case <-ctx.Done():
				return
			case <-time.After(32 * time.Millisecond):
			}
		}
		select {
		case <-ctx.Done():
			return
		default:
			now := time.Now()
			if epoch != s.stopEpoch.Load() || s.locked.Load() {
				endEdit(false, !s.locked.Load())
				response = nil
				summary = ""
				epoch = s.stopEpoch.Load()
			}
			if editing && front() != h {
				endEdit(false, false)
			}
			var m message
			for count := 0; count < 128 && ctx.Err() == nil; count++ {
				ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
				if ok == 0 {
					break
				}
				switch m.kind {
				case 0x312:
					switch islandKey(m.w) {
					case "open":
						go s.trayAction("open")
					case "dock":
						centered = true
						anchor, _ = winCursor()
						nextCheck = time.Time{}
					case "type":
						hidden = false
						focusRequested = true
					case "pin":
						s.pinned.Store(!s.pinned.Load())
						hidden = false
					case "hide":
						endEdit(false, true)
						hidden = !hidden
						focusRequested = false
					}
					continue
				case 0x201:
					if m.window == mic || m.window == stop {
						// Button's default mouse handler calls SetFocus.
						click = m.window
						continue
					}
					if m.window == edit {
						beginEdit()
						if !editing {
							continue
						}
					}
					if m.window == h || m.window == info || m.window == label {
						drag = true
						grab = winPoint{m.pt.x - layout.origin.x, m.pt.y - layout.origin.y}
						continue
					}
				case 0x205:
					s.stop(true)
					continue
				case 0x208:
					centered = true
					anchor, _ = winCursor()
					nextCheck = time.Time{}
					continue
				case 0x100:
					if m.w == 27 {
						endEdit(false, true)
						s.stop(true)
						continue
					}
					if m.w == 9 {
						controls := []uintptr{edit, mic, stop}
						step := 1
						if downNow(0x10) {
							step = 2
						}
						for j, c := range controls {
							if c == m.window {
								winUI.NewProc("SetFocus").Call(controls[(j+step)%3])
							}
						}
						continue
					}
					if m.w == 13 {
						if m.l&(1<<30) == 0 {
							if m.window == edit {
								endEdit(true, true)
							} else {
								click = m.window
							}
						}
						continue
					}
				}
				translate.Call(uintptr(unsafe.Pointer(&m)))
				dispatch.Call(uintptr(unsafe.Pointer(&m)))
			}
			if click != 0 {
				endEdit(false, true)
				if click == stop {
					s.stop(true)
				} else if click == mic {
					s.startMu.Lock()
					if s.assistant.status().Active {
						s.assistant.stop()
					} else if epoch == s.stopEpoch.Load() && (!s.detached.Load() || s.resident.Load()) {
						opts := request{RequireWake: s.barWake, LongPause: s.barPause, Mode: s.barMode}
						if err := s.startVoice(opts, true); err != nil {
							summary, until = err.Error(), now.Add(6*time.Second)
						}
					}
					s.startMu.Unlock()
				}
				click = 0
			}
			state := s.assistant.status()
			if !state.Active {
				if lastReply != "" && state.Reply == "" {
					lastReply, summary = "", ""
				}
				state.Phase = "Muted"
			}
			if pinned != s.pinned.Load() {
				pinned = s.pinned.Load()
				after := ^uintptr(1) // HWND_NOTOPMOST
				if pinned {
					after = ^uintptr(0)
					hidden = false
				}
				winUI.NewProc("SetWindowPos").Call(h, after, 0, 0, 0, 0, 0x13) // NOACTIVATE | NOMOVE | NOSIZE
			}
			if !now.Before(until) {
				response = nil
			}
			sharing := s.stream.Status().Active
			active = state.Active || sharing || editing || drag || response != nil || focusRequested
			if s.locked.Load() || hidden || (!pinned && !sharing && !focusRequested && !state.Active && !editing && !now.Before(until)) {
				if visible {
					show.Call(h, 0)
					drag = false
					visible = false
				}
				continue
			}
			if drag {
				if p, err := winCursor(); err == nil {
					anchor = winPoint{p.x - grab.x + layout.size.x/2, p.y - grab.y + layout.size.y/2}
					centered = false
					nextCheck = time.Time{}
				}
				drag = downNow(1)
			}
			if !now.Before(nextCheck) || !visible {
				nextCheck = now.Add(500 * time.Millisecond)
				next, ok := placeIsland(anchor, winPoint{layout.size.x / 2, layout.size.y / 2}, centered)
				if !ok {
					continue
				}
				if next != layout || !visible {
					layout = next
					anchor = winPoint{layout.origin.x + layout.size.x/2, layout.origin.y + layout.size.y/2}
					if paintIsland(h, layout.origin, layout.size, state.Phase, state.Vendor, now) != nil {
						s.stop(true)
						return
					}
					scale := func(n int32) uintptr { return uintptr(n * layout.size.x / 492) }
					move := func(c uintptr, x, y, w, height int32) {
						winUI.NewProc("MoveWindow").Call(c, scale(x), scale(y), scale(w), scale(height), 1)
					}
					move(label, 8, 12, 72, 22)
					move(edit, 82, 7, 231, 26)
					move(mic, 320, 5, 110, 30)
					move(stop, 436, 5, 51, 30)
					move(info, 9, 38, 474, 20)
					f, _, _ := winGDI.NewProc("CreateFontW").Call(^scale(15)+1, 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(trayString("Segoe UI"))))
					if f != 0 {
						for _, c := range []uintptr{label, edit, mic, stop, info} {
							send.Call(c, 0x30, f, 1)
						}
						if font != 0 {
							winGDI.NewProc("DeleteObject").Call(font)
						}
						font = f
					}
				}
			}
			if state.Active {
				response = nil
			}
			if state.Reply != lastReply && (state.Reply != "" || state.Active) {
				lastReply = state.Reply
				summary, until = lastReply, now.Add(9*time.Second)
			}
			select {
			case summary = <-response:
				response = nil
				until = now.Add(9 * time.Second)
			default:
			}
			if !now.Before(until) {
				summary = ""
			}
			name := "Mic: " + state.Phase
			if name != lastMic {
				setIslandName(mic, name)
				lastMic = name
			}
			detail := islandDestination(state.Vendor)
			g := s.access.read()
			if g.Input {
				detail += " · Input"
			}
			if g.MCP {
				detail += " · MCP"
			}
			if g.Window || len(g.Displays) > 0 {
				detail += " · View"
			}
			if s.access != nil && s.access.paused.Load() {
				detail = "Access paused"
			}
			if pinned {
				detail += " · Pinned"
			}
			if sharing {
				detail = "Screen sharing active"
			}
			if summary != "" {
				detail += "   ·   " + strings.Join(strings.Fields(summary), " ")
			}
			if detail != lastInfo {
				setIslandName(info, detail)
				lastInfo = detail
			}
			if !visible {
				show.Call(h, 8)
				visible = true
			}
			if focusRequested {
				focusRequested = false
				beginEdit()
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

// Uniform opacity lets native edit and button controls render in one window.
func paintIsland(h uintptr, origin, size winPoint, _ string, _ string, _ time.Time) error {
	ok, _, _ := winUI.NewProc("SetLayeredWindowAttributes").Call(h, 0, 241, 2)
	if ok == 0 {
		return islandUnavailable
	}
	ok, _, _ = winUI.NewProc("SetWindowPos").Call(h, 0, uintptr(origin.x), uintptr(origin.y), uintptr(size.x), uintptr(size.y), 0x14)
	if ok == 0 {
		return islandUnavailable
	}
	return nil
}
