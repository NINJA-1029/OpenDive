package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"
)

func watchFixture(w, h, q int, r image.Rectangle) []byte {
	p := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(p, p.Bounds(), image.NewUniform(color.RGBA{220, 210, 200, 255}), image.Point{}, draw.Src)
	draw.Draw(p, r, image.Black, image.Point{}, draw.Src)
	var b bytes.Buffer
	jpeg.Encode(&b, p, &jpeg.Options{Quality: q})
	return b.Bytes()
}
func TestWatchFixtures(t *testing.T) {
	base := sampleWatch(watchFixture(160, 120, 90, image.Rectangle{}))
	for name, r := range map[string]image.Rectangle{"noise": {}, "caret": image.Rect(20, 20, 21, 34), "badge": image.Rect(21, 18, 26, 23), "digit": image.Rect(31, 44, 34, 46)} {
		v := sampleWatch(watchFixture(160, 120, 77, r))
		if bytes.Equal(base.raw, v.raw) || base.equivalent(v) != (name == "noise" || name == "caret") {
			t.Fatal(name)
		}
	}
	if !base.equivalent(base) {
		t.Fatal("duplicate")
	}
}
func BenchmarkWatch(b *testing.B) {
	a := sampleWatch(watchFixture(1280, 720, 90, image.Rectangle{}))
	raw := watchFixture(1280, 720, 77, image.Rect(20, 20, 21, 34))
	b.Run("bytes", func(b *testing.B) {
		for b.Loop() {
			bytes.Equal(a.raw, raw)
		}
	})
	b.Run("visual", func(b *testing.B) {
		for b.Loop() {
			a.equivalent(sampleWatch(raw))
		}
	})
}
