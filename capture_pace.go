package main

import "time"

// Activity can bring the next sample forward, never ahead of the FPS cap.
// Polling remains bounded when a provider sends no events or floods them.
type samplePace struct {
	period        time.Duration
	last, burst   time.Time
	quiet, moving int
}

func (p *samplePace) next(start time.Time, changed bool) time.Duration {
	p.last = start
	p.burst = time.Time{}
	if changed {
		p.quiet = 0
		p.moving++
	} else {
		p.moving = 0
		p.quiet++
	}
	gap := p.period
	if p.quiet > 1 {
		gap = min(4*time.Second, gap<<min(4, p.quiet-1))
	}
	if p.moving > 4 {
		gap = max(gap, 500*time.Millisecond)
	}
	return max(20*time.Millisecond, gap-time.Since(start))
}

func (p *samplePace) settle(now time.Time) time.Duration {
	if p.burst.IsZero() {
		p.burst = now
	}
	due := min(220*time.Millisecond, time.Until(p.burst.Add(800*time.Millisecond)))
	gap := p.period
	if p.moving > 4 {
		gap = max(gap, 500*time.Millisecond)
	}
	return max(0, due, time.Until(p.last.Add(gap)))
}

var subscribeWindow = func(string, chan<- struct{}) func() { return func() {} }
