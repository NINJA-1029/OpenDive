package main

import (
	"bytes"
	"image"
	"image/jpeg"
)

// One reference per watch generation. Compare to the last image submitted,
// never to the previous sample, so incremental changes accumulate.
type watchSample struct {
	raw    []byte
	pixels *image.YCbCr
}

func sampleWatch(b []byte) watchSample {
	r := bytes.NewReader(b)
	cfg, e := jpeg.DecodeConfig(r)
	if e != nil || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 4096*2160 {
		return watchSample{raw: b}
	}
	r.Seek(0, 0)
	img, _ := jpeg.Decode(r)
	p, _ := img.(*image.YCbCr)
	return watchSample{b, p}
}
func (a watchSample) equivalent(b watchSample) bool {
	if bytes.Equal(a.raw, b.raw) {
		return true
	}
	p, q := a.pixels, b.pixels
	if p == nil || q == nil || p.Rect != q.Rect || p.SubsampleRatio != q.SubsampleRatio {
		return false
	}
	// Strong chroma changes may be an isoluminant warning badge.
	n := 0
	for i, u := range p.Cb {
		if delta8(u, q.Cb[i]) > 36 || delta8(p.Cr[i], q.Cr[i]) > 36 {
			n++
			if n >= 3 {
				return false
			}
		}
	}
	x0, x1, y0, count := p.Rect.Dx(), -1, -1, 0
	for y := 0; y < p.Rect.Dy(); y++ {
		for x := 0; x < p.Rect.Dx(); x++ {
			if delta8(p.Y[y*p.YStride+x], q.Y[y*q.YStride+x]) <= 38 {
				continue
			}
			if y0 < 0 {
				y0 = y
			}
			x0 = min(x0, x)
			x1 = max(x1, x)
			count++
			if count >= 3 && (x1 > x0 || y-y0 > 28) {
				return false
			}
		}
	}
	// Suppress only a single short vertical caret or isolated speckles.
	return count < 3 || count >= 8
}
func delta8(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
