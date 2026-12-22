package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"strings"
)

func init() {
	readDesktop = func() (desktopState, error) {
		if !trayUserDesktop() || escapeDown() {
			return desktopState{}, interrupted
		}
		h, _, _ := getFront.Call()
		t, err := inspectWindow(h)
		if err != nil || t.pid == uint32(os.Getpid()) {
			return desktopState{}, staleDesktop
		}
		for _, d := range monitors() {
			if d.X == 0 && d.Y == 0 && d.W > 1 && d.H > 1 {
				return boundState(d, t)
			}
		}
		return desktopState{}, layoutChanged
	}
	activeDisplay = func() (desktopState, error) {
		if !trayUserDesktop() || escapeDown() {
			return desktopState{}, interrupted
		}
		h, _, _ := getFront.Call()
		t, err := inspectWindow(h)
		if err != nil || t.pid == uint32(os.Getpid()) {
			return desktopState{}, staleDesktop
		}
		d, ok := displayForRect(monitors(), int(t.area.left), int(t.area.top), t.Width, t.Height)
		if !ok {
			return desktopState{}, layoutChanged
		}
		return boundState(d, t)
	}
	desktopTarget = resolveDesktopTarget
}

func resolveDesktopTarget(state desktopState, a Action, screen bool) (string, Action, error) {
	if a.Kind == "open" && !screen {
		return "", a, nil
	}
	h, _, _ := getFront.Call()
	d := state.display
	pointer := a.Kind != "press" && a.Kind != "type"
	if screen && pointer {
		p := winPoint{int32(d.X + (a.X*(d.W-1)+500)/1000), int32(d.Y + (a.Y*(d.H-1)+500)/1000)}
		child, _, _ := locate.Call(p.pair())
		h, _, _ = getRoot.Call(child, 2)
	}
	t, err := inspectWindow(h)
	if err != nil || t.pid == uint32(os.Getpid()) || t.ID != state.focus {
		return "", a, staleDesktop
	}
	switch strings.ToLower(t.App) {
	case "cmd.exe", "powershell.exe", "pwsh.exe", "windowsterminal.exe", "conhost.exe", "regedit.exe", "credentialuibroker.exe", "consent.exe":
		return "", a, needAccess
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, t.pid)
	if err != nil {
		return "", a, needAccess
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token) != nil {
		return "", a, needAccess
	}
	defer token.Close()
	if !unelevated(token) {
		return "", a, needAccess
	}
	if screen && pointer {
		convert := func(x, y int) (int, int) {
			dx := d.X + (x*(d.W-1)+500)/1000 - int(t.area.left)
			dy := d.Y + (y*(d.H-1)+500)/1000 - int(t.area.top)
			if dx < 0 || dy < 0 || dx >= t.Width || dy >= t.Height {
				return -1, -1
			}
			return (dx*1000 + (t.Width-1)/2) / (t.Width - 1), (dy*1000 + (t.Height-1)/2) / (t.Height - 1)
		}
		a.X, a.Y = convert(a.X, a.Y)
		if a.Kind == "drag" || a.Kind == "arrow" || a.Kind == "highlight" {
			a.X2, a.Y2 = convert(a.X2, a.Y2)
		}
		if err := validate(a, true); err != nil {
			return "", a, err
		}
	}
	return t.ID, a, nil
}

func boundState(d display, t winTarget) (desktopState, error) {
	f := foregroundFocus()
	if !t.front() || f.window != 0 && f.window != t.handle {
		return desktopState{}, staleDesktop
	}
	return desktopState{display: d, focus: t.ID, app: t.App, title: t.Title, x: int(t.area.left), y: int(t.area.top), control: f}, nil
}
func init() {
	switchApp = func(ctx context.Context, before desktopState, ref string, allowed func() bool, resolved *desktopState) error {
		ws, err := listWindows()
		if err != nil {
			return err
		}
		ds := monitors()
		var apps []appChoice
		for _, w := range ws {
			t, e := lookupWindow(w.ID)
			if e != nil || t.pid == uint32(os.Getpid()) {
				continue
			}
			if d, ok := displayForRect(ds, int(t.area.left), int(t.area.top), t.Width, t.Height); ok {
				apps = append(apps, appChoice{t.ID, t.App, d})
			}
		}
		id, e := chooseApp(ref, before.focus, apps, ds)
		if e != nil {
			return e
		}
		t, e := lookupWindow(id)
		if e != nil {
			return staleDesktop
		}
		now, e := activeDisplay()
		if e != nil || now != before || !allowed() {
			return staleDesktop
		}
		if e = t.activate(ctx); e != nil {
			return e
		}
		after, e := activeDisplay()
		*resolved = after
		if e != nil || after.focus != id || !allowed() {
			return staleDesktop
		}
		return nil
	}
}
