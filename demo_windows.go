package main

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func init() { openExample = launchExample; placeExample = arrangeExample }

func standardTarget(t winTarget) bool {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, t.pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	return unelevated(token)
}

func waitExample(ctx context.Context, allowed func() bool, app, title string, old map[uintptr]bool) (winTarget, error) {
	var prev Window
	for i := 0; i < 30; i++ {
		if !allowed() || desktopDelay(ctx) != nil || escapeDown() {
			return winTarget{}, interrupted
		}
		h, _, _ := getFront.Call()
		t, e := inspectWindow(h)
		if e == nil && !old[h] && strings.EqualFold(t.App, app) && strings.HasPrefix(t.Title, title) {
			if prev == t.Window && standardTarget(t) {
				return t, nil
			}
			prev = t.Window
		} else {
			prev = Window{}
		}
	}
	return winTarget{}, errors.New("A new demo window was not ready. Existing documents were left untouched.")
}

func launchExample(ctx context.Context, allowed func() bool) (demoPair, error) {
	var pair demoPair
	old := map[uintptr]bool{}
	wins, err := listWindows()
	if err != nil {
		return pair, err
	}
	for _, w := range wins {
		if t, e := lookupWindow(w.ID); e == nil {
			old[t.handle] = true
		}
	}
	var edge string
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFiles} {
		base, e := windows.KnownFolderPath(folder, 0)
		if e != nil {
			continue
		}
		path := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		if fi, e := os.Stat(path); e == nil && fi.Mode().IsRegular() {
			edge = path
			break
		}
	}
	if edge == "" {
		return pair, errors.New("The demo needs Microsoft Edge.")
	}
	start := func(exe string, args ...string) error {
		if !allowed() || ctx.Err() != nil || escapeDown() {
			return interrupted
		}
		c := exec.Command(exe, args...)
		c.Dir = filepath.Dir(exe)
		if c.Start() != nil {
			return errors.New("Could not start the demo application.")
		}
		return c.Process.Release()
	}
	if err = start(edge, "--new-window", "https://example.com/"); err != nil {
		return pair, err
	}
	browser, err := waitExample(ctx, allowed, "msedge.exe", "Example Domain", old)
	if err != nil {
		return pair, err
	}
	pair.browser = browser.ID
	// Copy only the public fixture title. Never copy browser profile names,
	// URLs, clipboard data or text from an existing document.
	title, _, _ := strings.Cut(browser.Title, " - ")
	if title != "Example Domain" || !allowed() {
		return pair, staleDesktop
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return pair, needAccess
	}
	file, err := os.CreateTemp("", "OpenDive-example-*.txt")
	if err != nil {
		return pair, errors.New("Cannot create a disposable note.")
	}
	_, err = file.WriteString(title + "\r\n")
	if file.Close() != nil || err != nil {
		return pair, errors.New("Cannot write the disposable note.")
	}
	if err = start(filepath.Join(system, "notepad.exe"), file.Name()); err != nil {
		return pair, err
	}
	note, err := waitExample(ctx, allowed, "notepad.exe", strings.TrimSuffix(filepath.Base(file.Name()), ".txt"), old)
	if err != nil {
		return pair, err
	}
	pair.note = note.ID
	return pair, nil
}

func arrangeExample(ctx context.Context, p demoPair, allowed func() bool) (demoPair, error) {
	b, e := lookupWindow(p.browser)
	if e != nil || !strings.EqualFold(b.App, "msedge.exe") || !strings.HasPrefix(b.Title, "Example Domain") || !standardTarget(b) {
		return p, staleDesktop
	}
	n, e := lookupWindow(p.note)
	if e != nil || !strings.EqualFold(n.App, "notepad.exe") || !strings.HasPrefix(n.Title, "OpenDive-example-") || !standardTarget(n) {
		return p, staleDesktop
	}
	d, ok := displayForRect(monitors(), int(b.area.left), int(b.area.top), b.Width, b.Height)
	if !ok {
		return p, layoutChanged
	}
	for i, t := range []winTarget{b, n} {
		if !allowed() || ctx.Err() != nil || escapeDown() {
			return p, interrupted
		}
		if p.swapped {
			i = 1 - i
		}
		x := d.X + i*(d.W/2)
		fresh, err := lookupWindow(t.ID)
		if err != nil || fresh.Title != t.Title {
			return p, staleDesktop
		}
		if zoom, _, _ := winUI.NewProc("IsZoomed").Call(t.handle); zoom != 0 {
			winUI.NewProc("ShowWindowAsync").Call(t.handle, 9)
			if desktopDelay(ctx) != nil {
				return p, interrupted
			}
		}
		fresh, err = inspectWindow(t.handle)
		if err != nil || fresh.pid != t.pid || fresh.processBorn != t.processBorn || fresh.Title != t.Title || !allowed() || escapeDown() {
			return p, staleDesktop
		}
		ok, _, _ := winUI.NewProc("SetWindowPos").Call(t.handle, 0, uintptr(x), uintptr(d.Y), uintptr(d.W/2), uintptr(d.H*9/10), 0x4014)
		if ok == 0 {
			return p, staleDesktop
		}
		verified := false
		for tries := 0; tries < 20; tries++ {
			select {
			case <-ctx.Done():
				return p, interrupted
			case <-time.After(75 * time.Millisecond):
			}
			after, err := inspectWindow(t.handle)
			if err != nil || after.pid != t.pid || after.processBorn != t.processBorn || after.Title != t.Title {
				return p, staleDesktop
			}
			if max(int(after.area.left)-x, x-int(after.area.left)) <= 16 && max(after.Width-d.W/2, d.W/2-after.Width) <= 24 {
				if t.handle == b.handle {
					p.browser = after.ID
				} else {
					p.note = after.ID
				}
				verified = true
				break
			}
		}
		if !verified {
			return p, staleDesktop
		}
	}
	return p, nil
}
