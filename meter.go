package main

import (
	"math"
	"time"
)

// Only peak levels leave the speech worker. Keep them separate from the
// recognition queue so a busy display can't drop a spoken command.
type waveMeter struct {
	bars [42]uint8
	next time.Time
}

func (m *waveMeter) advance(now time.Time, peak uint8) {
	if !m.next.IsZero() && now.Sub(m.next) > 300*time.Millisecond {
		m.bars = [42]uint8{}
	}
	m.next = now.Add(64 * time.Millisecond)
	copy(m.bars[:], m.bars[1:])
	m.bars[len(m.bars)-1] = min(100, peak)
}

func showMeter(v voiceStatus, summary string, sharing, paused bool) bool {
	return v.Active && (v.Vendor == "" || v.Vendor == "offline") && !sharing && !paused &&
		(v.Phase == "Hearing" || (v.Phase == "Listening" && summary == ""))
}

// Distances are measured in logical pixels. Blend the outermost physical
// pixel for smooth strokes at fractional Windows display scales.
func coverage(d, scale float64) float64 {
	return min(1., max(0., .5-d*scale))
}

func micPixel(x, y, scale float64, active bool) uint32 {
	x = math.Abs(x)
	r := math.Hypot(x, y)
	shade := 0.
	if active {
		shade = 62 * coverage(math.Abs(r-17.5)-.5, scale)
		// A 13px rounded square, with a clear gap to the stop ring.
		d := math.Hypot(max(0., x-3.5), max(0., math.Abs(y)-3.5)) - 3
		shade += 250 * coverage(d, scale)
	} else {
		capsule := math.Hypot(x, max(0., math.Abs(y+3)-3.1))
		bowl := math.Hypot(x, max(0., y))
		d := math.Abs(capsule-3.9) - .85
		d = min(d, max(math.Abs(bowl-7.6)-.85, -y-1.4))
		d = min(d, math.Hypot(x, max(0., math.Abs(y-9.2)-1.8))-.85)
		shade = 245 * coverage(d, scale)
	}
	return uint32(shade+.5) * 0x010101
}

func (m *waveMeter) pixel(x, y, w, h int) uint32 {
	step := float64(w) / float64(len(m.bars))
	scale := float64(h) / 38
	index := min(len(m.bars)-1, int(float64(x)/step))
	level := math.Sqrt(float64(m.bars[index]) / 100)
	dx := float64(x) + .5 - (float64(index)+.5)*step
	dy := math.Abs(float64(y) + .5 - float64(h)/2)
	dist := math.Hypot(dx, max(0., dy-level*12*scale)) - 1.25*scale
	intensity := (90 + 165*level) * coverage(dist, 1)
	return uint32(intensity+.5) * 0x010101
}
