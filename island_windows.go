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
	x, y, w, h := compactBounds(info.work, dpi, point.x-offset.x, point.y-offset.y, centered)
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
	if i.stitch(ctx, s) {
		return
	}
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
	edit := create(h, "EDIT", "", 0x40010080, 0)
	mic := create(h, "BUTTON", "Start microphone", 0x50010000, 0)
	info := create(h, "STATIC", "Ask OpenDive…", 0x5000c180, 0)
	if edit == 0 || mic == 0 || info == 0 {
		return
	}
	var listening, waving bool
	var meter waveMeter
	defer stylePart(mic, &listening, nil)()
	defer stylePart(info, &waving, &meter)()
	send := winUI.NewProc("SendMessageW")
	send.Call(edit, 0xc5, 512, 0)
	var oldProc uintptr
	var click uintptr
	// Use standard controls for keyboard navigation and native accessibility.
	proc := syscall.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
		switch msg {
		case 15:
			drawBarPart(hwnd, false, false, nil)
			return 0
		case 20:
			return 1
		case 0x21:
			return 3 // MA_NOACTIVATE
		case 0x111:
			if w>>16 == 0 && l == mic {
				click = l
				return 0
			}
		case 0x138, 0x133:
			winGDI.NewProc("SetTextColor").Call(w, 0xf5f5f5)
			winGDI.NewProc("SetBkColor").Call(w, barBG)
			winGDI.NewProc("SetDCBrushColor").Call(w, barBG)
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
	anchor, _ = winCursor()
	centered, drag, editing := true, false, false
	summon := false
	var hidden, pinned, focusRequested, micDown bool
	var target voiceFocus
	var response chan string
	var until, nextCheck time.Time
	var summary, lastReply, lastMic, lastInfo string
	summary, until = "Basic mode · check WebView2", time.Now().Add(9*time.Second)
	epoch := s.stopEpoch.Load()
	front := func() uintptr { f, _, _ := getFront.Call(); return f }
	beginEdit := func() {
		if editing || s.locked.Load() || !trayUserDesktop() {
			return
		}
		target = i.voiceFocus()
		if target.window == h {
			summary, until = "Focus an app first.", time.Now().Add(5*time.Second)
			return
		}
		winUI.NewProc("SetForegroundWindow").Call(h)
		if front() != h {
			return
		}
		editing = true
		winUI.NewProc("ShowWindow").Call(info, 0)
		winUI.NewProc("ShowWindow").Call(edit, 8)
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
		winUI.NewProc("ShowWindow").Call(edit, 0)
		winUI.NewProc("ShowWindow").Call(info, 8)
		text := syscall.UTF16ToString(buf[:])
		if submit && needsActionGrant(text) && !s.chooseLocal(h, false, epoch) {
			submit = false
			summary, until = "Command cancelled.", time.Now().Add(3*time.Second)
		}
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
		if submit && target.window == 0 && front() == h {
			// Launch and help work without an editor. Targeted actions still
			// require a nonempty matching voiceFocus in respondTurn.
			e = voiceEvent{kind: "typed", text: text}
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
			if s.revealBar.Swap(false) {
				hidden = false
				s.pinned.Store(true)
				if !editing {
					anchor, _ = winCursor()
					summon = true
					centered = false
					nextCheck = time.Time{}
				}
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
						centered, summon = true, false
						anchor, _ = winCursor()
						nextCheck = time.Time{}
					case "type":
						if !editing {
							anchor, _ = winCursor()
							summon = true
							centered = false
							nextCheck = time.Time{}
						}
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
					micDown = m.window == mic
					if micDown {
						continue
					}
					if m.window == info || m.window == edit {
						beginEdit()
						if m.window == info || !editing {
							continue
						}
					}
					if m.window == h {
						drag = true
						grab = winPoint{m.pt.x - layout.origin.x, m.pt.y - layout.origin.y}
						continue
					}
				case 0x202:
					wasMic := micDown
					micDown = false
					if m.window == mic && wasMic {
						click = mic
						continue
					}
				case 0x205:
					if m.window == mic && !s.assistant.status().Active && !s.locked.Load() && trayUserDesktop() {
						summary, until = pickOverlayMic(h), time.Now().Add(5*time.Second)
					} else {
						s.stop(true)
					}
					continue
				case 0x208:
					centered, summon = true, false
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
						controls := []uintptr{edit, mic}
						step := 1
						for j, c := range controls {
							if c == m.window {
								winUI.NewProc("SetFocus").Call(controls[(j+step)%len(controls)])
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
				if click == mic {
					if !s.assistant.status().Active && !s.chooseLocal(h, true, epoch) {
						click = 0
						summary, until = "Microphone off.", now.Add(3*time.Second)
						continue
					}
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
				offset := winPoint{layout.size.x / 2, layout.size.y / 2}
				if summon {
					offset = winPoint{-18, -24}
				}
				next, ok := placeIsland(anchor, offset, centered)
				if ok {
					summon = false
				}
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
					scale := func(n int32) uintptr { return uintptr(n * layout.size.x / 348) }
					move := func(c uintptr, x, y, w, height int32) {
						winUI.NewProc("MoveWindow").Call(c, scale(x), scale(y), scale(w), scale(height), 1)
					}
					move(edit, 46, 14, 248, 23)
					move(info, 46, 5, 248, 38)
					move(mic, 302, 4, 40, 40)
					region, _, _ := winGDI.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(layout.size.x+1), uintptr(layout.size.y+1), scale(48), scale(48))
					if region != 0 {
						if ok, _, _ := winUI.NewProc("SetWindowRgn").Call(h, region, 1); ok == 0 {
							winGDI.NewProc("DeleteObject").Call(region)
						}
					}
					f, _, _ := winGDI.NewProc("CreateFontW").Call(^scale(15)+1, 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(trayString("Segoe UI"))))
					if f != 0 {
						for _, c := range []uintptr{edit, mic, info} {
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
			name := "Start microphone"
			if state.Active {
				name = "Stop microphone · " + state.Phase
			}
			if name != lastMic {
				listening = state.Active
				setIslandName(mic, name)
				winUI.NewProc("InvalidateRect").Call(mic, 0, 1)
				lastMic = name
			}
			detail := overlayHint(state, summary, sharing, s.access != nil && s.access.paused.Load())
			wasWaving := waving
			waving = !editing && showMeter(state, summary, sharing, s.access != nil && s.access.paused.Load())
			if !waving {
				meter = waveMeter{}
				s.assistant.takePeak()
			}
			if detail != lastInfo {
				setIslandName(info, detail)
				lastInfo = detail
			}
			if waving && !now.Before(meter.next) {
				meter.advance(now, s.assistant.takePeak())
				winUI.NewProc("InvalidateRect").Call(info, 0, 0)
			} else if wasWaving != waving {
				winUI.NewProc("InvalidateRect").Call(info, 0, 1)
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
		return "Offline"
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
	ok, _, _ := winUI.NewProc("SetLayeredWindowAttributes").Call(h, 0, 255, 2)
	if ok == 0 {
		return islandUnavailable
	}
	ok, _, _ = winUI.NewProc("SetWindowPos").Call(h, 0, uintptr(origin.x), uintptr(origin.y), uintptr(size.x), uintptr(size.y), 0x14)
	if ok == 0 {
		return islandUnavailable
	}
	return nil
}
