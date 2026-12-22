package main

import (
	"context"
	"image"
	"sync"
	"time"
)

type localTextKey struct{}
type localLine struct {
	Text   string
	Bounds [4]int
}

func matchLines(q readQuery, lines []localLine, area image.Rectangle) (observation, error) {
	var result observation
	if len(lines) > 512 || q.Kind == "button" {
		return result, noReading
	}
	for _, l := range lines {
		x, y, w, h := l.Bounds[0], l.Bounds[1], l.Bounds[2], l.Bounds[3]
		if x < 0 || y < 0 || w < 2 || h < 6 || w > area.Dx()-x || h > area.Dy()-y || len(l.Text) > 256 || unsafePrompt(l.Text, nil) {
			continue
		}
		name := normalizedSpeech(l.Text)
		state := ""
		if q.Kind == "label" && name != "" && name == q.Label {
			state = "visible"
		}
		if q.Kind == "export" {
			switch name {
			case "export complete", "export finished", "export completed", "export successful", "export succeeded":
				state = "complete"
			case "export failed", "export cancelled", "export canceled", "export error":
				state = "failed"
			case "exporting", "export in progress":
				state = "working"
			}
		}
		if state != "" {
			if result.State != "" {
				return observation{}, noReading
			}
			result = observation{state, l.Bounds, "OCR"}
		}
	}
	if result.State == "" {
		return observation{}, noReading
	}
	return result, nil
}

// Keep one in-flight read. No persistent text cache or replay across grants.
type readKey struct {
	grant  *grantSet
	source readSource
	query  readQuery
	epoch  uint64
}
type readFlight struct {
	key    readKey
	done   chan struct{}
	result observation
	err    error
}
type readGroup struct {
	sync.Mutex
	f *readFlight
}

func (b *readGroup) run(ctx context.Context, k readKey, work func() (observation, error)) (observation, error) {
	b.Lock()
	if f := b.f; f != nil {
		b.Unlock()
		if f.key != k {
			return observation{}, noReading
		}
		select {
		case <-ctx.Done():
			return observation{}, ctx.Err()
		case <-f.done:
			return f.result, f.err
		}
	}
	f := &readFlight{key: k, done: make(chan struct{})}
	b.f = f
	b.Unlock()
	f.result, f.err = work()
	b.Lock()
	b.f = nil
	close(f.done)
	b.Unlock()
	return f.result, f.err
}

var readPixels = func(context.Context, readSource, readQuery, []int) (observation, error) {
	return observation{}, noReading
}

func resolveRead(ctx context.Context, k readKey, current func() bool) (observation, error) {
	task, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	defer func() { stop(); <-done }()
	go func() {
		defer close(done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-task.Done():
				return
			case <-ticker.C:
				if !current() {
					stop()
					return
				}
			}
		}
	}()
	child, cancel := context.WithTimeout(task, 2500*time.Millisecond)
	defer cancel()
	q := k.query
	// A custom mask disables reading UIA names. Still check for password fields.
	if len(k.grant.Mask) > 0 {
		q = readQuery{Kind: "guard"}
	}
	out, err := inspectControls(child, k.source, q)
	if err != nil || child.Err() != nil || !current() {
		return observation{}, noReading
	}
	if out.State != "" {
		return out, nil
	}
	if k.query.Kind == "button" {
		return observation{}, noReading
	}
	return readPixels(task, k.source, k.query, k.grant.Mask)
}
