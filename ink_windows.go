package main

import (
	"context"
	"errors"
	"image"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var inkUnavailable = errors.New("Windows could not display the annotation")

func annotate(ctx context.Context, id string, a Action) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, v := range []int{a.X, a.Y, a.X2, a.Y2} {
		if v < 0 || v > 1000 {
			return errors.New("annotation coordinates must be between 0 and 1000")
		}
	}
	t, err := lookupWindow(id)
	if err != nil {
		return err
	}
	pos := t.point(a.X, a.Y)
	if a.Kind == "point" && a.Text == "" {
		return guideRing(ctx, pos)
	}
	end := t.point(a.X2, a.Y2)
	view := image.Rect(int(t.area.left), int(t.area.top), int(t.area.right), int(t.area.bottom))
	g, err := layoutInk(view, image.Pt(int(pos.x), int(pos.y)), image.Pt(int(end.x), int(end.y)), a)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, err := showInk(g)
	if err != nil {
		return err
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	check := time.NewTicker(125 * time.Millisecond)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return nil
		case <-check.C:
			current, e := lookupWindow(id)
			if e != nil || current.area != t.area {
				return staleWindow
			}
		}
	}
}

// A layered, click-through tool window consumes no foreground input. The
// black color key makes the undrawn part of the bitmap fully transparent.
func showInk(g inkShape) (uintptr, error) {
	origin := winPoint{int32(g.bounds.Min.X), int32(g.bounds.Min.Y)}
	size := winPoint{int32(g.bounds.Dx()), int32(g.bounds.Dy())}
	w, h := uintptr(size.x), uintptr(size.y)
	screen, _, _ := winUI.NewProc("GetDC").Call(0)
	if screen == 0 {
		return 0, inkUnavailable
	}
	defer winUI.NewProc("ReleaseDC").Call(0, screen)
	dc, _, _ := winGDI.NewProc("CreateCompatibleDC").Call(screen)
	if dc == 0 {
		return 0, inkUnavailable
	}
	defer winGDI.NewProc("DeleteDC").Call(dc)
	bmp, _, _ := winGDI.NewProc("CreateCompatibleBitmap").Call(screen, w, h)
	if bmp == 0 {
		return 0, inkUnavailable
	}
	defer winGDI.NewProc("DeleteObject").Call(bmp)
	selectObj := winGDI.NewProc("SelectObject")
	old, _, _ := selectObj.Call(dc, bmp)
	if old == 0 {
		return 0, inkUnavailable
	}
	defer selectObj.Call(dc, old)
	if ok, _, _ := winGDI.NewProc("PatBlt").Call(dc, 0, 0, w, h, 0x42); ok == 0 {
		return 0, inkUnavailable
	}
	if err := drawInk(dc, g); err != nil {
		return 0, err
	}
	name, _ := syscall.UTF16PtrFromString("STATIC")
	const layeredPopup = 0x08000000 | 0x80000 | 0x80 | 0x20 | 8
	window, _, _ := winUI.NewProc("CreateWindowExW").Call(layeredPopup, uintptr(unsafe.Pointer(name)), 0, 0x80000000, uintptr(origin.x), uintptr(origin.y), w, h, 0, 0, 0, 0)
	if window == 0 {
		return 0, inkUnavailable
	}
	var source winPoint
	ok, _, _ := winUI.NewProc("UpdateLayeredWindow").Call(window, screen, uintptr(unsafe.Pointer(&origin)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&source)), 0, 0, 1)
	if ok == 0 {
		winUI.NewProc("DestroyWindow").Call(window)
		return 0, inkUnavailable
	}
	winUI.NewProc("ShowWindow").Call(window, 8)
	return window, nil
}

func drawInk(dc uintptr, g inkShape) error {
	selectObj := winGDI.NewProc("SelectObject")
	stock := winGDI.NewProc("GetStockObject")
	remove := winGDI.NewProc("DeleteObject")
	var brush uintptr
	if g.text != "" {
		brush, _, _ = winGDI.NewProc("CreateSolidBrush").Call(0x4e281e)
		if brush == 0 {
			return inkUnavailable
		}
		defer remove.Call(brush)
	}
	hollow, _, _ := stock.Call(5) // HOLLOW_BRUSH
	oldBrush, _, _ := selectObj.Call(dc, hollow)
	defer selectObj.Call(dc, oldBrush)
	origin := g.bounds.Min
	start, end := g.start.Sub(origin), g.end.Sub(origin)
	// A white keyline preserves contrast on dark or similarly colored windows.
	for _, stroke := range []struct{ width, color uintptr }{{9, 0xffffff}, {5, 0xe64733}} {
		pen, _, _ := winGDI.NewProc("CreatePen").Call(0, stroke.width, stroke.color)
		if pen == 0 {
			return inkUnavailable
		}
		prev, _, _ := selectObj.Call(dc, pen)
		var ok uintptr
		switch g.kind {
		case "point", "circle":
			r := g.radius
			ok, _, _ = winGDI.NewProc("Ellipse").Call(dc, uintptr(start.X-r), uintptr(start.Y-r), uintptr(start.X+r+1), uintptr(start.Y+r+1))
		case "highlight":
			r := image.Rectangle{Min: start, Max: end}.Canon()
			ok, _, _ = winGDI.NewProc("RoundRect").Call(dc, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Max.X+1), uintptr(r.Max.Y+1), 14, 14)
		case "arrow":
			point := func(p image.Point) winPoint { return winPoint{int32(p.X), int32(p.Y)} }
			path := [5]winPoint{point(start), point(end), point(g.leftWing.Sub(origin)), point(end), point(g.rightWing.Sub(origin))}
			ok, _, _ = winGDI.NewProc("Polyline").Call(dc, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
		}
		selectObj.Call(dc, prev)
		remove.Call(pen)
		if ok == 0 {
			return inkUnavailable
		}
	}
	if g.text == "" {
		return nil
	}
	label, err := syscall.UTF16PtrFromString(g.text)
	if err != nil {
		return err
	}
	selectObj.Call(dc, brush)
	box := g.label.Sub(origin)
	winGDI.NewProc("RoundRect").Call(dc, uintptr(box.Min.X), uintptr(box.Min.Y), uintptr(box.Max.X), uintptr(box.Max.Y), 12, 12)
	font, _, _ := stock.Call(17) // DEFAULT_GUI_FONT
	selectObj.Call(dc, font)
	winGDI.NewProc("SetBkMode").Call(dc, 1)
	winGDI.NewProc("SetTextColor").Call(dc, 0xffffff)
	rect := winRect{int32(box.Min.X + 8), int32(box.Min.Y), int32(box.Max.X - 8), int32(box.Max.Y)}
	const centerLine = 1 | 4 | 0x20 | 0x800 | 0x8000
	if height, _, _ := winUI.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(label)), 0xffffffff, uintptr(unsafe.Pointer(&rect)), centerLine); height == 0 {
		return inkUnavailable
	}
	return nil
}
