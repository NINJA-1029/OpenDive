package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	inactive      = errors.New("target lost focus — select the window and try again")
	interrupted   = errors.New("input interrupted — release keys or mouse buttons and try again")
	unknownAction = errors.New("action unavailable in this mode")
	inject        = winUI.NewProc("SendInput")
	locate        = winUI.NewProc("WindowFromPoint")
	position      = winUI.NewProc("SetCursorPos")
	postWin       = winUI.NewProc("PostMessageW")
)

// The x64 INPUT union is aligned on an eight-byte boundary. KEYBDINPUT
// occupies only the first 24 bytes; MOUSEINPUT uses all 32.
type inputRecord struct {
	class              uint32
	_                  uint32
	payload            [4]uint32
	timeOrExtra, extra uintptr
}

func mouseRecord(flags uint32, wheel int) inputRecord {
	return inputRecord{payload: [4]uint32{0, 0, uint32(wheel), flags}}
}
func keyboardRecord(code, flags uint32) inputRecord {
	return inputRecord{class: 1, payload: [4]uint32{code, flags}}
}
func sendRecords(records ...inputRecord) error {
	n, _, _ := inject.Call(uintptr(len(records)), uintptr(unsafe.Pointer(&records[0])), unsafe.Sizeof(records[0]))
	if n == 0 {
		return errors.New("Windows rejected input — check app privileges")
	}
	if int(n) != len(records) {
		// A partial insertion might have left a button or modifier down.
		for _, r := range records[n:] {
			if (r.class == 1 && r.payload[1]&2 != 0) || (r.class == 0 && r.payload[3]&(4|16) != 0) {
				inject.Call(1, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
			}
		}
		return errors.New("Windows rejected input — check app privileges")
	}
	return nil
}

var vkByName = map[string]uint32{
	"ctrl": 17, "shift": 16, "alt": 18, "backspace": 8, "tab": 9, "enter": 13, "esc": 27, "escape": 27, "space": 32,
	"pageup": 33, "pagedown": 34, "end": 35, "home": 36, "left": 37, "up": 38, "right": 39, "down": 40,
	"insert": 45, "delete": 46, "=": 187, "+": 187, "plus": 187, ",": 188, "-": 189, "minus": 189, ".": 190, "/": 191, "[": 219, "]": 221,
}

func init() {
	for c := 'a'; c <= 'z'; c++ {
		vkByName[string(c)] = uint32(c - 'a' + 'A')
	}
	for c := '0'; c <= '9'; c++ {
		vkByName[string(c)] = uint32(c)
	}
	for i := 1; i <= 12; i++ {
		vkByName[fmt.Sprintf("f%d", i)] = uint32(111 + i)
	}
}
func chord(name string) ([]uint32, error) {
	if name == "+" || strings.HasSuffix(name, "++") {
		name = strings.TrimSuffix(name, "+") + "plus"
	}
	parts := strings.Split(strings.ToLower(name), "+")
	keys := make([]uint32, 0, len(parts))
	for i, s := range parts {
		vk, ok := vkByName[s]
		if !ok || (vk >= 16 && vk <= 18) != (i < len(parts)-1) {
			return nil, errors.New("unsupported key combination")
		}
		keys = append(keys, vk)
	}
	return keys, nil
}
func drivePress(name string) error {
	keys, e := chord(name)
	if e != nil {
		return e
	}
	records := make([]inputRecord, 2*len(keys))
	for i, v := range keys {
		var flags uint32
		if (v >= 33 && v <= 40) || v == 45 || v == 46 {
			flags = 1
		}
		records[i] = keyboardRecord(v, flags)
		records[len(records)-1-i] = keyboardRecord(v, flags|2)
	}
	return sendRecords(records...)
}
func driveRune(r rune) error {
	var events []inputRecord
	for _, c := range utf16.Encode([]rune{r}) {
		// KEYEVENTF_UNICODE carries a UTF-16 unit in the scan-code field.
		events = append(events, keyboardRecord(uint32(c)<<16, 4), keyboardRecord(uint32(c)<<16, 6))
	}
	return sendRecords(events...)
}

func pauseWin(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
func (t winTarget) front() bool {
	h, _, _ := getFront.Call()
	return h == t.handle
}
func (t winTarget) activate(ctx context.Context) error {
	if !t.front() {
		winUI.NewProc("SetForegroundWindow").Call(t.handle)
		if e := pauseWin(ctx, 100*time.Millisecond); e != nil {
			return e
		}
		if !t.front() {
			if e := t.requestFocus(ctx); e != nil {
				return e
			}
		}
	}
	if e := pauseWin(ctx, pacing(speed(ctx), 90, 120, 320)); e != nil {
		return e
	}
	fresh, e := lookupWindow(t.ID)
	if e != nil || fresh.Title != t.Title {
		return staleWindow
	}
	return nil
}

func (t winTarget) check(ctx context.Context, foreground, dragging bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	thread, pid := ownerOf(t.handle)
	var r winRect
	ok, _, _ := getBounds.Call(t.handle, uintptr(unsafe.Pointer(&r)))
	if ok == 0 || t.thread != thread || t.pid != pid || t.area != r {
		return staleWindow
	}
	if escapeDown() {
		return interrupted
	}
	if !foreground {
		return nil
	}
	if !t.front() {
		return inactive
	}
	if (!dragging && downNow(1)) || downNow(2) || downNow(4) || downNow(16) || downNow(17) || downNow(18) || downNow(91) || downNow(92) {
		return interrupted
	}
	return nil
}

func winCursor() (winPoint, error) {
	var p winPoint
	ok, _, _ := getPos.Call(uintptr(unsafe.Pointer(&p)))
	if ok == 0 {
		return p, interrupted
	}
	return p, nil
}
func unmoved(p winPoint) bool {
	pos, e := winCursor()
	return e == nil && p == pos
}
func (t winTarget) aim(p winPoint) error {
	under, _, _ := locate.Call(p.pair())
	if !t.owns(under) {
		return errors.New("another window covers this point")
	}
	ok, _, _ := position.Call(uintptr(p.x), uintptr(p.y))
	if ok == 0 || !unmoved(p) {
		return interrupted
	}
	return nil
}

type guiThreadInfo struct {
	size, flags                               uint32
	active, focus, capture, menu, move, caret uintptr
	caretRect                                 winRect
}

func (t winTarget) keyboardWindow() (uintptr, error) {
	var info guiThreadInfo
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := getFocusInfo.Call(t.thread, uintptr(unsafe.Pointer(&info)))
	if ok != 0 && info.focus == 0 && t.owns(info.caret) {
		return info.caret, nil
	}
	if ok == 0 || !t.owns(info.focus) {
		return 0, errors.New("click the target text field first, or use Drive")
	}
	return info.focus, nil
}

// Standard Win32 password controls set ES_PASSWORD or a masking character.
// Custom-drawn applications can implement fields without a native Edit control.
func protectedEdit(hwnd uintptr) bool {
	var class [128]uint16
	winUI.NewProc("GetClassNameW").Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if !strings.Contains(strings.ToLower(syscall.UTF16ToString(class[:])), "edit") {
		return false
	}
	style, _, _ := winUI.NewProc("GetWindowLongW").Call(hwnd, ^uintptr(15))
	if style&0x20 != 0 {
		return true
	}
	var mask uintptr
	ok, _, _ := winUI.NewProc("SendMessageTimeoutW").Call(hwnd, 0xd2, 0, 0, 2, 120, uintptr(unsafe.Pointer(&mask)))
	return ok == 0 || mask != 0
}

func checkTyping(p winPoint) error {
	if !unmoved(p) {
		return interrupted
	}
	for key := uintptr(8); key <= 0x5a; key++ {
		if downNow(key) {
			return interrupted
		}
	}
	return nil
}

// WM_CHAR is addressed to the original editor. Sending global keyboard input
// here could deliver a character to another app between checking and typing.
// Wait for delivery with a timeout so a stalled editor cannot queue more text.
func (t winTarget) typeVoice(ctx context.Context, s string, expected voiceFocus) error {
	if t.handle != expected.window || !expected.matches(foregroundFocus()) {
		return inactive
	}
	var name [128]uint16
	winUI.NewProc("GetClassNameW").Call(expected.control, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	class := strings.ToLower(syscall.UTF16ToString(name[:]))
	if class != "edit" && !strings.HasPrefix(class, "richedit") {
		return inactive
	}
	p, err := winCursor()
	if err != nil {
		return err
	}
	send := winUI.NewProc("SendMessageTimeoutW")
	const abortIfHungOrExited = 0x2 | 0x20
	for _, r := range s {
		if protectedEdit(expected.control) {
			return errors.New("cannot type into a protected control")
		}
		if err := t.check(ctx, true, false); err != nil {
			return err
		}
		if err := checkTyping(p); err != nil {
			return err
		}
		if !expected.matches(foregroundFocus()) {
			return inactive
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			ok, _, _ := send.Call(expected.control, 0x102, uintptr(unit), 1, abortIfHungOrExited, 120, 0)
			if ok == 0 {
				return interrupted
			}
		}
		if err := pauseWin(ctx, pacing(speed(ctx), 10, 14, 35)); err != nil {
			return err
		}
	}
	return nil
}

func (t winTarget) typeText(ctx context.Context, s string, drive bool) error {
	focus, e := t.keyboardWindow()
	if e != nil {
		return e
	}
	if protectedEdit(focus) {
		return errors.New("cannot type into a protected control")
	}
	p, e := winCursor()
	if drive && e != nil {
		return e
	}
	for _, r := range s {
		if e := t.check(ctx, drive, false); e != nil {
			return e
		}
		h, e := t.keyboardWindow()
		if e != nil || h != focus {
			return inactive
		}
		if drive {
			if err := checkTyping(p); err != nil {
				return err
			}
			if e := driveRune(r); e != nil {
				return e
			}
		} else {
			for _, unit := range utf16.Encode([]rune{r}) {
				if e := t.post(focus, 0x102, uintptr(unit), 1); e != nil {
					return e
				}
			}
		}
		if e := pauseWin(ctx, pacing(speed(ctx), 10, 14, 35)); e != nil {
			return e
		}
	}
	return nil
}

func (t winTarget) dragTo(ctx context.Context, start, end winPoint) (err error) {
	if e := sendRecords(mouseRecord(2, 0)); e != nil {
		return e
	}
	defer func() {
		if e := sendRecords(mouseRecord(4, 0)); err == nil {
			err = e
		}
	}()
	prev := start
	for n := int32(1); n <= 32; n++ {
		if e := pauseWin(ctx, pacing(speed(ctx), 7, 10, 22)); e != nil {
			return e
		}
		if e := t.check(ctx, true, true); e != nil {
			return e
		}
		if !unmoved(prev) {
			return interrupted
		}
		p := winPoint{start.x + (end.x-start.x)*n/32, start.y + (end.y-start.y)*n/32}
		if e := t.aim(p); e != nil {
			return e
		}
		prev = p
	}
	return nil
}

func (t winTarget) drive(ctx context.Context, a Action) error {
	binding, bound := ctx.Value(desktopBinding{}).(desktopState)
	if bound {
		current, err := boundState(binding.display, t)
		if err != nil || current != binding {
			return staleDesktop
		}
		if a.Kind == "type" {
			return t.typeVoice(ctx, a.Text, binding.control)
		}
		if a.Kind == "press" && !binding.control.matches(foregroundFocus()) {
			return staleDesktop
		}
	} else if e := t.activate(ctx); e != nil {
		return e
	}
	if e := t.check(ctx, true, false); e != nil {
		return e
	}
	switch a.Kind {
	case "type":
		return t.typeText(ctx, a.Text, true)
	case "press":
		return drivePress(a.Key)
	case "move", "click", "double", "right", "drag", "scroll":
	default:
		return unknownAction
	}
	p := t.point(a.X, a.Y)
	if e := t.aim(p); e != nil {
		return e
	}
	if e := t.check(ctx, true, false); e != nil {
		return e
	}
	if !unmoved(p) {
		return interrupted
	}
	switch a.Kind {
	case "move":
		return nil
	case "drag":
		return t.dragTo(ctx, p, t.point(a.X2, a.Y2))
	case "scroll":
		return sendRecords(mouseRecord(0x800, -120*a.Amount))
	case "right":
		return sendRecords(mouseRecord(8, 0), mouseRecord(16, 0))
	case "double":
		return sendRecords(mouseRecord(2, 0), mouseRecord(4, 0), mouseRecord(2, 0), mouseRecord(4, 0))
	default:
		return sendRecords(mouseRecord(2, 0), mouseRecord(4, 0))
	}
}

func (t winTarget) post(h, msg, w, l uintptr) error {
	if !t.owns(h) {
		return staleWindow
	}
	ok, _, _ := postWin.Call(h, msg, w, l)
	if ok == 0 {
		return errors.New("window refused background input")
	}
	return nil
}
func (t winTarget) postKey(h, v uintptr) error {
	sc, _, _ := winUI.NewProc("MapVirtualKeyW").Call(v, 0)
	param := 1 | (sc << 16)
	if e := t.post(h, 0x100, v, param); e != nil {
		return e
	}
	return t.post(h, 0x101, v, param|0xc0000000)
}
func (t winTarget) background(ctx context.Context, a Action) error {
	if e := t.check(ctx, false, false); e != nil {
		return e
	}
	switch a.Kind {
	case "type":
		return t.typeText(ctx, a.Text, false)
	case "press":
		keys, e := chord(a.Key)
		if e != nil || len(keys) != 1 {
			return errors.New("use Drive for shortcuts")
		}
		h, e := t.keyboardWindow()
		if e != nil {
			return e
		}
		return t.postKey(h, uintptr(keys[0]))
	case "move", "click", "double", "right", "scroll":
	default:
		return unknownAction
	}
	screen := t.point(a.X, a.Y)
	h := t.handle
	var client winPoint
	for depth := 0; depth < 24; depth++ {
		if !t.owns(h) {
			return staleWindow
		}
		client = screen
		if ok, _, _ := winUI.NewProc("ScreenToClient").Call(h, uintptr(unsafe.Pointer(&client))); ok == 0 {
			return staleWindow
		}
		child, _, _ := winUI.NewProc("ChildWindowFromPointEx").Call(h, client.pair(), 7)
		if child == 0 {
			return errors.New("use Drive outside the client area")
		}
		if child == h {
			break
		}
		h = child
	}
	l := client.words()
	if a.Kind == "move" {
		return t.post(h, 0x200, 0, l)
	}
	if a.Kind == "scroll" {
		return t.post(h, 0x20a, uintptr(uint16(-a.Amount*120))<<16, screen.words())
	}
	button, mask := uintptr(0x201), uintptr(1)
	if a.Kind == "right" {
		button, mask = 0x204, 2
	}
	if e := t.post(h, button, mask, l); e != nil {
		return e
	}
	if e := t.post(h, button+1, 0, l); e != nil {
		return e
	}
	if a.Kind == "double" {
		if e := t.post(h, 0x203, 1, l); e != nil {
			return e
		}
		return t.post(h, 0x202, 0, l)
	}
	return nil
}

func perform(ctx context.Context, id, mode string, a Action) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if escapeDown() {
		return interrupted
	}
	if a.Kind == "scroll" && a.X == 0 && a.Y == 0 {
		a.X = 500
		a.Y = 500
	}
	if a.Kind == "open" {
		if mode == "drive" {
			return openBuiltIn(a.Text)
		}
		if mode == "guide" {
			return nil
		}
		return unknownAction
	}
	for _, v := range []int{a.X, a.Y, a.X2, a.Y2} {
		if v < 0 || v > 1000 {
			return errors.New("point outside target")
		}
	}
	t, e := lookupWindow(id)
	if e != nil {
		return e
	}
	switch mode {
	case "drive":
		return t.drive(ctx, a)
	case "background":
		return t.background(ctx, a)
	case "guide":
		if a.Kind == "type" || a.Kind == "press" {
			return nil
		}
		if isInk(a.Kind) {
			return annotate(ctx, id, a)
		}
		return guideRing(ctx, t.point(a.X, a.Y))
	}
	return unknownAction
}

// A pair of transparent, non-activating popup rings. Use stock static controls
// so that showing a guide never needs to dispatch application input.
func guideRing(ctx context.Context, p winPoint) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := syscall.UTF16PtrFromString("STATIC")
	for _, size := range []int32{62, 58, 50} {
		style := uintptr(0x80000004)
		if size == 58 {
			style = 0x80000006
		}
		h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x080800a8, uintptr(unsafe.Pointer(name)), 0, style, uintptr(p.x-size/2), uintptr(p.y-size/2), uintptr(size), uintptr(size), 0, 0, 0, 0)
		if h == 0 {
			return errors.New("guide overlay unavailable")
		}
		defer winUI.NewProc("DestroyWindow").Call(h)
		ellipse := winGDI.NewProc("CreateEllipticRgn")
		s := uintptr(size)
		outer, _, _ := ellipse.Call(0, 0, s, s)
		inner, _, _ := ellipse.Call(8, 8, s-8, s-8)
		if inner != 0 {
			defer winGDI.NewProc("DeleteObject").Call(inner)
		}
		combined, _, _ := winGDI.NewProc("CombineRgn").Call(outer, outer, inner, 4)
		if combined == 0 {
			winGDI.NewProc("DeleteObject").Call(outer)
			return errors.New("cannot draw guide")
		}
		if ok, _, _ := winUI.NewProc("SetWindowRgn").Call(h, outer, 1); ok == 0 {
			winGDI.NewProc("DeleteObject").Call(outer)
			return errors.New("cannot place guide")
		}
		winUI.NewProc("SetLayeredWindowAttributes").Call(h, 0, 235, 2)
		winUI.NewProc("ShowWindow").Call(h, 8)
		winUI.NewProc("UpdateWindow").Call(h)
	}
	return pauseWin(ctx, 1700*time.Millisecond)
}

// If focus belongs to the browser, Windows may require a direct gesture in
// this process to activate the target. Offer a short-lived native button.
// It never steals focus on creation. The user can also switch manually.
func (t winTarget) requestFocus(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	button, _ := syscall.UTF16PtrFromString("BUTTON")
	label, _ := syscall.UTF16PtrFromString("OpenDive   •   Switch to " + t.App + " and run step")
	w := min(620, max(380, 290+len(t.App)*9))
	x := int(t.area.left) + (t.Width-w)/2
	y := int(t.area.top) + 54
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x88, uintptr(unsafe.Pointer(button)), uintptr(unsafe.Pointer(label)), 0x80000000, uintptr(x), uintptr(y), uintptr(w), 52, 0, 0, 0, 0)
	if h != 0 {
		defer winUI.NewProc("DestroyWindow").Call(h)
		if font, _, _ := winGDI.NewProc("GetStockObject").Call(17); font != 0 {
			winUI.NewProc("SendMessageW").Call(h, 0x30, font, 1)
		}
		winUI.NewProc("ShowWindow").Call(h, 8)
		winUI.NewProc("UpdateWindow").Call(h)
	}
	var msg struct {
		hwnd    uintptr
		event   uint32
		w, l    uintptr
		time    uint32
		pointer winPoint
		spare   uint32
	}
	peek, dispatch := winUI.NewProc("PeekMessageW"), winUI.NewProc("DispatchMessageW")
	deadline := time.Now().Add(7 * time.Second)
	for !t.front() {
		if time.Now().After(deadline) {
			return inactive
		}
		if err := t.check(ctx, false, false); err != nil {
			return err
		}
		if h != 0 {
			for i := 0; i < 32; i++ {
				available, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), h, 0, 0, 1)
				if available == 0 {
					break
				}
				if msg.event == 0x10 || (msg.event == 0x100 && msg.w == 27) {
					return interrupted
				}
				dispatch.Call(uintptr(unsafe.Pointer(&msg)))
				if msg.event == 0x202 && int16(msg.l) >= 0 && int(int16(msg.l)) < w && int16(msg.l>>16) >= 0 && int16(msg.l>>16) < 52 {
					winUI.NewProc("SetForegroundWindow").Call(t.handle)
				}
			}
		}
		if err := pauseWin(ctx, 25*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func speed(ctx context.Context) string { v, _ := ctx.Value(speedKey{}).(string); return v }
