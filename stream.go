package main

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"
)

// Captured tracks the last successful sample. Seq changes only when the
// pixels encoded in the JPEG change, even if a viewer polls more frequently.
type StreamInfo struct {
	Active   bool   `json:"active"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Seq      uint64 `json:"seq"`
	Captured int64  `json:"captured"`
	Changed  int    `json:"changed"`
	FPS      int    `json:"fps"`
	Error    string `json:"error"`
}

// The native capture backend already checks the selected handle twice.
// Bind both checks to the approved title without enumerating other windows.
type captureSelection struct{}

func captureContext(ctx context.Context, selected Window) context.Context {
	return context.WithValue(ctx, captureSelection{}, selected)
}

func checkSelection(ctx context.Context, current Window) error {
	if selected, ok := ctx.Value(captureSelection{}).(Window); ok && selected != current {
		return errors.New("window changed. Refresh and select the window again")
	}
	return ctx.Err()
}

type streamRun struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// windowStream holds one selected window and only its newest image.
// Capture is serialized separately so a stalled app cannot block Stop.
type windowStream struct {
	mu      sync.Mutex
	current *streamRun
	info    StreamInfo
	frame   []byte
	serial  uint64

	once sync.Once
	slot chan struct{}
}

func (s *windowStream) gate() chan struct{} {
	s.once.Do(func() { s.slot = make(chan struct{}, 1) })
	return s.slot
}

// Snapshot is for task observations and final pre-input checks. Never use a
// preview frame for these checks. fx.capture must be the raw desktop backend.
func (s *windowStream) Snapshot(ctx context.Context, fx effects, id string) ([]byte, error) {
	if fx.capture == nil || id == "" {
		return nil, errors.New("select a window to capture")
	}
	gate := s.gate()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case gate <- struct{}{}:
	}
	defer func() { <-gate }()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	frame, err := fx.capture(ctx, id)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if len(frame) == 0 {
		return nil, errors.New("window returned an empty image")
	}
	return frame, nil
}

// clearLocked invalidates in-flight results before a new selection is used.
func (s *windowStream) clearLocked(reason string) {
	if s.current != nil {
		s.current.cancel()
	}
	s.current = nil
	s.frame = nil
	s.info = StreamInfo{Error: reason}
}

func (s *windowStream) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked("")
}

func (s *windowStream) Start(ctx context.Context, fx effects, id string, fps int) error {
	return s.startSelected(ctx, fx, id, "", fps)
}

func (s *windowStream) startSelected(ctx context.Context, fx effects, id, title string, fps int) error {
	if fps < 1 || fps > 5 {
		return errors.New("choose a stream rate from 1 to 5 frames per second")
	}
	if id == "" || fx.windows == nil || fx.capture == nil {
		return errors.New("select a visible window to stream")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	child, cancel := context.WithCancel(ctx)
	run := &streamRun{ctx: child, cancel: cancel}
	s.mu.Lock()
	s.clearLocked("")
	s.current = run
	s.mu.Unlock()

	// Check the same screen-sharing restrictions as a planned step. Native
	// capture rechecks identity and bounds around each PrintWindow call.
	probe := task{request: request{ID: id}, model: true}
	check := engine{fx: fx}
	err := check.target(&probe)
	if err == nil && title != "" && title != probe.target.Title {
		err = errors.New("window title changed. Refresh and select the window again")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if run != s.current {
		return context.Canceled
	}
	if child.Err() != nil {
		s.clearLocked("")
		return child.Err()
	}
	if err != nil {
		s.clearLocked(err.Error())
		return err
	}
	s.info = StreamInfo{Active: true, ID: id, Title: probe.target.Title, FPS: fps}
	run.ctx = captureContext(child, probe.target)
	go s.pump(run, fx, id, time.Second/time.Duration(fps))
	return nil
}

func (s *windowStream) pump(run *streamRun, fx effects, id string, period time.Duration) {
	pace := samplePace{period: period}
	events := make(chan struct{}, 1)
	unsubscribe := subscribeWindow(id, events)
	defer unsubscribe()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-run.ctx.Done():
			s.mu.Lock()
			if s.current == run {
				s.clearLocked("")
			}
			s.mu.Unlock()
			return
		case <-events:
			if !pace.last.IsZero() && (pace.burst.IsZero() || time.Since(pace.burst) < 800*time.Millisecond) {
				timer.Reset(pace.settle(time.Now()))
			}
			continue
		case <-timer.C:
		}
		started := time.Now()
		frame, err := s.Snapshot(run.ctx, fx, id)
		now := time.Now()
		s.mu.Lock()
		if run != s.current {
			s.mu.Unlock()
			return
		}
		if run.ctx.Err() != nil || err != nil {
			reason := ""
			if run.ctx.Err() == nil {
				reason = err.Error()
			}
			s.clearLocked(reason)
			s.mu.Unlock()
			return
		}
		s.info.Captured = now.UnixMilli()
		different := !bytes.Equal(s.frame, frame)
		if different {
			s.serial++
			s.info.Seq = s.serial
			s.info.Changed++
			s.frame = frame
		}
		s.mu.Unlock()
		// Do not accumulate missed ticks or catch up with a burst of frames.
		timer.Reset(pace.next(started, different))
	}
}

func (s *windowStream) Status() StreamInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil && s.current.ctx.Err() != nil {
		return StreamInfo{}
	}
	return s.info
}

// Latest returns immutable bytes. Slow readers can skip directly to the
// newest frame. A stopped, cancelled or failed stream never serves an image.
func (s *windowStream) Latest(after uint64) (StreamInfo, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != nil && s.current.ctx.Err() != nil {
		return StreamInfo{}, nil
	}
	if !s.info.Active || s.info.Seq <= after {
		return s.info, nil
	}
	return s.info, s.frame
}
