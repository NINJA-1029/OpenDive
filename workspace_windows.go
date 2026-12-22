package main

import (
	"context"
	"fmt"
	"image"

	"runtime"
	"syscall"
	"unsafe"
)

// The device name, physical rectangle, monitor handle and DPI all participate
// in the opaque identifier. A new output never inherits a checked box.
var visitMonitor = syscall.NewCallback(func(h, dc uintptr, r *winRect, result *[]display) uintptr {
	var info struct {
		size       uint32
		area, work winRect
		flags      uint32
		device     [32]uint16
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := islandWorkArea.Call(h, uintptr(unsafe.Pointer(&info)))
	var x, y uint32
	if ok == 0 || islandMonitorDPI.Find() != nil {
		return 0
	}
	hr, _, _ := islandMonitorDPI.Call(h, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
	if hr != 0 || x == 0 {
		return 0
	}
	a := info.area
	id := fmt.Sprintf("%s/%x/%v/%d", syscall.UTF16ToString(info.device[:]), h, a, x)
	*result = append(*result, display{id, int(a.left), int(a.top), int(a.right - a.left), int(a.bottom - a.top), int(x)})
	return 1
})

func init() {
	monitors = func() []display {
		var ds []display
		ok, _, _ := winUI.NewProc("EnumDisplayMonitors").Call(0, 0, visitMonitor, uintptr(unsafe.Pointer(&ds)))
		if ok == 0 {
			return nil
		}
		return ds
	}
	sampleDesktop = sampleMonitor
	primaryImage = capturePrimary
}
func (s *service) exclusions() ([2]winRect, error) {
	var out [2]winRect
	host := s.island.host.Load()
	if !s.detached.Load() && !s.island.alive() {
		return out, needAccess
	}
	for i, h := range []uintptr{host, s.island.bar.Load()} {
		if h == 0 {
			continue
		}
		visible, _, _ := winUI.NewProc("IsWindowVisible").Call(h)
		iconic, _, _ := winUI.NewProc("IsIconic").Call(h)
		if visible == 0 || iconic != 0 {
			continue
		}
		ok, _, _ := getBounds.Call(h, uintptr(unsafe.Pointer(&out[i])))
		if ok == 0 {
			return out, needAccess
		}
	}
	return out, nil
}
func capturePrimary(ctx context.Context, s *service, g *grantSet) ([]byte, error) {
	for _, d := range monitors() {
		want, ok := ctx.Value(displayContext{}).(display)
		if ok && want.ID != "" && (want != d || !g.follow && (d.X != 0 || d.Y != 0)) {
			continue
		}
		if (!ok || want.ID == "") && (d.X != 0 || d.Y != 0) || d.W <= 1 || d.H <= 1 {
			continue
		}
		longest := max(1440, d.W, d.H)
		w, h := max(1, d.W*1440/longest), max(1, d.H*1440/longest)
		raw, omit, err := monitorPixels(ctx, s, d, uintptr(w), uintptr(h))
		if err != nil {
			return nil, err
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for i := 0; i < len(raw); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = raw[i+2], raw[i+1], raw[i], 255
		}
		for _, r := range omit {
			if r != (winRect{}) {
				cover(img, image.Rect((int(r.left)-d.X)*w/d.W, (int(r.top)-d.Y)*h/d.H, (int(r.right)-d.X)*w/d.W, (int(r.bottom)-d.Y)*h/d.H))
			}
		}
		if err := protectImage(ctx, img, g.Mask); err != nil {
			return nil, err
		}
		if _, err := selected([]string{d.ID}, monitors()); err != nil {
			return nil, err
		}
		if r, ok := ctx.Value(regionKey{}).(region); ok {
			if r.state.display != d {
				return nil, layoutChanged
			}
			img, err = r.crop(img)
			if err != nil {
				return nil, err
			}
		}
		return encodeRegion(img)
	}
	return nil, layoutChanged
}

func monitorPixels(ctx context.Context, s *service, d display, cols, rows uintptr) ([]byte, [2]winRect, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	omit, err := s.exclusions()
	if err != nil {
		return nil, [2]winRect{}, err
	}
	dc, _, _ := winUI.NewProc("GetDC").Call(0)
	if dc == 0 {
		return nil, [2]winRect{}, needAccess
	}
	defer winUI.NewProc("ReleaseDC").Call(0, dc)
	// Never copy a rectangular
	// virtual desktop containing pixels from an unselected monitor.
	mem, _, _ := winGDI.NewProc("CreateCompatibleDC").Call(dc)
	if mem == 0 {
		return nil, [2]winRect{}, needAccess
	}
	defer winGDI.NewProc("DeleteDC").Call(mem)
	bmp, _, _ := winGDI.NewProc("CreateCompatibleBitmap").Call(dc, cols, rows)
	if bmp == 0 {
		return nil, [2]winRect{}, needAccess
	}
	defer winGDI.NewProc("DeleteObject").Call(bmp)
	sel := winGDI.NewProc("SelectObject")
	old, _, _ := sel.Call(mem, bmp)
	if old == 0 {
		return nil, [2]winRect{}, needAccess
	}
	if ok, _, _ := winGDI.NewProc("SetStretchBltMode").Call(mem, 3); ok == 0 {
		return nil, [2]winRect{}, needAccess
	}
	ok, _, _ := winGDI.NewProc("StretchBlt").Call(mem, 0, 0, cols, rows, dc, uintptr(d.X), uintptr(d.Y), uintptr(d.W), uintptr(d.H), 0xcc0020)
	sel.Call(mem, old)
	if ok == 0 {
		return nil, [2]winRect{}, needAccess
	}
	raw := make([]byte, cols*rows*4)
	hdr := dibHeader{size: 40, width: int32(cols), height: -int32(rows), planes: 1, bpp: 32}
	n, _, _ := winGDI.NewProc("GetDIBits").Call(mem, bmp, 0, rows, uintptr(unsafe.Pointer(&raw[0])), uintptr(unsafe.Pointer(&hdr)), 0)
	after, err := s.exclusions()
	if n != rows || err != nil || after != omit || ctx.Err() != nil {
		return nil, [2]winRect{}, needAccess
	}
	return raw, omit, nil
}
func sampleMonitor(ctx context.Context, s *service, d display) (grid, error) {
	raw, omit, err := monitorPixels(ctx, s, d, cols, rows)
	if err != nil {
		return grid{}, err
	}
	var frame grid
	count := 0
	for i := range frame {
		x, y := i%cols, i/cols
		skip := false
		for _, r := range omit {
			if r != (winRect{}) && d.X+x*d.W/cols < int(r.right)+16 && d.X+(x+1)*d.W/cols > int(r.left)-16 && d.Y+y*d.H/rows < int(r.bottom)+16 && d.Y+(y+1)*d.H/rows > int(r.top)-16 {
				skip = true
			}
		}
		if skip || maskedCell(x, y, s.access.read().Mask) {
			continue
		}
		j := 4 * i
		frame[i] = byte(1 + (int(raw[j])+2*int(raw[j+1])+int(raw[j+2]))*254/1020)
		count++
	}
	if count == 0 {
		return grid{}, needAccess
	}
	return frame, nil
}
