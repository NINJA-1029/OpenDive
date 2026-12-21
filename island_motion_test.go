package main

import (
	"testing"
	"time"
)

func TestHoverMotion(t *testing.T) {
	start := time.Now()
	base := paneSize{180, 44, 22}
	over := paneSize{240, 48, 24}
	motion := paneMotion{to: base}
	hover := islandMessage{Width: 240, Height: 48, Radius: 24}
	motion.target(start, hover)
	last := base
	for i := 1; i <= 20; i++ {
		now := start.Add(time.Duration(i) * 16 * time.Millisecond)
		frame := motion.at(now)
		if frame.width <= last.width || frame.width-last.width > 4.6 || frame.height < last.height || frame.radius*2 != frame.height {
			t.Fatalf("discontinuity %v -> %v", last, frame)
		}
		motion.target(now, hover)
		last = frame
	}
	if last != over {
		t.Fatal(last)
	}
	reverse := start.Add(135 * time.Millisecond)
	mid := motion.at(reverse)
	motion.target(reverse, islandMessage{Width: 180, Height: 44, Radius: 22})
	if motion.at(reverse) != mid || motion.at(reverse.Add(20*time.Millisecond)).width >= mid.width || motion.at(reverse.Add(320*time.Millisecond)) != base {
		t.Fatal("reversal snapped or stalled")
	}
	hover.Reduced = true
	motion.target(start.Add(time.Second), hover)
	if motion.at(start.Add(time.Second)) != over {
		t.Fatal("reduced motion ignored")
	}
}
