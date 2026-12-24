package main

import (
	"math"
	"time"
)

// The WebView sends destinations. Sample the curve on the window thread so
// resizing never waits on a JavaScript frame or replays queued sizes.
type paneSize struct{ width, height, radius float64 }
type paneMotion struct {
	from, to paneSize
	start    time.Time
	duration time.Duration
}

func (m paneMotion) at(now time.Time) paneSize {
	if m.duration == 0 || !now.Before(m.start.Add(m.duration)) {
		return m.to
	}
	t := max(0., float64(now.Sub(m.start))/float64(m.duration))
	t = t * t * (3 - 2*t)
	lerp := func(a, b float64) float64 { return a + (b-a)*t }
	return paneSize{lerp(m.from.width, m.to.width), lerp(m.from.height, m.to.height), lerp(m.from.radius, m.to.radius)}
}

func (m *paneMotion) target(now time.Time, msg islandMessage) {
	to := paneSize{float64(max(44, min(640, msg.Width))), float64(max(44, min(520, msg.Height))), float64(max(12, min(32, msg.Radius)))}
	if msg.Reduced {
		*m = paneMotion{to: to}
		return
	}
	if m.to == to {
		return
	}
	// Retrace the same curve on pointer reversals. Restarting the easing
	// from zero on each enter/leave makes the bar hesitate under the cursor.
	if m.from == to && now.Before(m.start.Add(m.duration)) {
		elapsed := max(time.Duration(0), now.Sub(m.start))
		m.from, m.to = m.to, m.from
		m.start = now.Add(elapsed - m.duration)
		return
	}
	from := m.at(now)
	// Short reversals should not take as long as a full expansion.
	distance := max(math.Abs(from.width-to.width), math.Abs(from.height-to.height))
	duration := time.Duration(110+210*min(1., distance/60)) * time.Millisecond
	*m = paneMotion{from: from, to: to, start: now, duration: duration}
}
