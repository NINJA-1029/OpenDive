package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"
)

func TestRegionIsolation(t *testing.T) {
	for _, origin := range []int{-1600, 0} {
		d := display{X: origin, W: 1600, H: 900, DPI: 144}
		r := region{desktopState{display: d}, image.Rect(origin+400, 200, origin+600, 400)}
		img := image.NewRGBA(image.Rect(0, 0, 800, 450))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
		draw.Draw(img, image.Rect(200, 100, 300, 200), image.White, image.Point{}, draw.Src)
		if err := maskRegions(img, []int{30, 30, 31, 31}, nil); err != nil {
			t.Fatal(err)
		}
		small, e := r.crop(img)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := encodeRegion(small)
		if e != nil {
			t.Fatal(e)
		}
		full, _ := encodeRegion(img)
		p, e := jpeg.Decode(bytes.NewReader(raw))
		if e != nil || p.Bounds() != image.Rect(0, 0, 100, 100) || len(raw) >= len(full) {
			t.Fatal(e, len(raw))
		}
		t.Log("crop and full bytes", len(raw), len(full))
		for y := 0; y < 100; y++ {
			for x := 0; x < 100; x++ {
				a, b, _, _ := p.At(x, y).RGBA()
				if a > b+4000 {
					t.Fatal("outside color leaked")
				}
			}
		}
		if a, _, _, _ := p.At(44, 37).RGBA(); a > 32000 {
			t.Fatal("mask lost")
		}
		if pt, e := r.point(r, 1000, 1000); e != nil || pt != image.Pt(origin+599, 399) {
			t.Fatal(pt, e)
		}
		moved := r
		moved.state.display.DPI++
		if _, e := r.point(moved, 500, 500); e == nil {
			t.Fatal("stale")
		}
		if _, e := r.point(r, -1, 20); e == nil {
			t.Fatal("outside")
		}
	}
}
