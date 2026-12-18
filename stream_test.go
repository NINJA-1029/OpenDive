package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func streamFixture(grab func(context.Context, string) ([]byte, error)) effects {
	return effects{
		windows: func() ([]Window, error) {
			return []Window{
				{ID: "a", Title: "Document", App: "editor.exe"},
				{ID: "b", Title: "Image", App: "paint.exe"},
				{ID: "shell", Title: "Prompt", App: "PwSh.ExE"},
			}, nil
		},
		capture: grab,
	}
}

func streamWait(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("stream did not reach expected state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStreamFrameSelection(t *testing.T) {
	t.Parallel()
	var s windowStream
	defer s.Stop()
	var calls, lists atomic.Int32
	var pixels atomic.Value
	pixels.Store("first")
	fx := streamFixture(func(ctx context.Context, id string) ([]byte, error) {
		if id != "a" {
			return nil, errors.New("unexpected window")
		}
		calls.Add(1)
		return []byte(pixels.Load().(string)), nil
	})
	windows := fx.windows
	fx.windows = func() ([]Window, error) { lists.Add(1); return windows() }
	if err := s.Start(t.Context(), fx, "a", 5); err != nil {
		t.Fatal(err)
	}
	streamWait(t, func() bool { return s.Status().Seq > 0 })
	first, b := s.Latest(0)
	if first.Title != "Document" || first.ID != "a" || first.FPS != 5 || first.Captured <= 0 || first.Changed != 1 || string(b) != "first" {
		t.Fatalf("first image: %#v %q", first, b)
	}
	streamWait(t, func() bool { return s.Status().Captured > first.Captured })
	same, empty := s.Latest(first.Seq)
	if len(empty) != 0 || same.Seq != first.Seq || same.Changed != 1 {
		t.Fatal("duplicate published")
	}
	pixels.Store("second")
	streamWait(t, func() bool { return s.Status().Changed == 2 })
	pixels.Store("third")
	streamWait(t, func() bool { return s.Status().Changed == 3 })
	last, image := s.Latest(first.Seq)
	if last.Seq != first.Seq+2 || string(image) != "third" || string(b) != "first" {
		t.Fatal("slow reader did not skip to latest frame")
	}
	if calls.Load() < 4 || lists.Load() != 1 {
		t.Fatal("unnecessary window enumeration or missing samples")
	}
	s.Stop()
	if state, data := s.Latest(0); state.Active || state.ID != "" || state.Title != "" || data != nil {
		t.Fatal("stopped stream retained content")
	}
}

func TestStreamWindowLossClearsImage(t *testing.T) {
	t.Parallel()
	var s windowStream
	defer s.Stop()
	var lost atomic.Bool
	fx := streamFixture(func(context.Context, string) ([]byte, error) {
		if lost.Load() {
			return nil, errors.New("window resized")
		}
		return []byte("private"), nil
	})
	if err := s.Start(t.Context(), fx, "a", 5); err != nil {
		t.Fatal(err)
	}
	streamWait(t, func() bool { return s.Status().Seq > 0 })
	lost.Store(true)
	streamWait(t, func() bool { return !s.Status().Active })
	info, frame := s.Latest(0)
	if info.Error != "window resized" || frame != nil || info.ID != "" {
		t.Fatal("window loss failed to clear preview", info)
	}
}

func TestStreamRestartRevokesOutstandingCapture(t *testing.T) {
	t.Parallel()
	var s windowStream
	defer s.Stop()
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	fx := streamFixture(func(ctx context.Context, id string) ([]byte, error) {
		if id == "a" {
			close(firstStarted)
			<-release // simulate an uninterruptible PrintWindow call
		}
		return []byte(id), nil
	})
	if err := s.Start(t.Context(), fx, "a", 5); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("capture never started")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := s.Start(ctx, fx, "b", 5); err != nil {
		t.Fatal(err)
	}
	close(release)
	streamWait(t, func() bool { return s.Status().Seq > 0 })
	before, b := s.Latest(0)
	if before.ID != "b" || string(b) != "b" || before.Changed != 1 {
		t.Fatal("stale frame after restart")
	}
	cancel()
	if info, frame := s.Latest(0); info.Active || frame != nil {
		t.Fatal("cancelled stream visible")
	}
	if err := s.Start(t.Context(), fx, "b", 5); err != nil {
		t.Fatal(err)
	}
	streamWait(t, func() bool { return s.Status().Seq > before.Seq })
	if _, b = s.Latest(before.Seq); string(b) != "b" {
		t.Fatal("sequence reset hid new selection")
	}
}

func TestStreamSnapshotSharesNativeCaptureSlot(t *testing.T) {
	t.Parallel()
	var s windowStream
	defer s.Stop()
	var concurrent, attempts atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	fx := streamFixture(func(ctx context.Context, id string) ([]byte, error) {
		if concurrent.Add(1) > 1 {
			t.Error("parallel desktop capture")
		}
		defer concurrent.Add(-1)
		if attempts.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []byte(id), nil
	})
	if err := s.Start(t.Context(), fx, "a", 5); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no capture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err := s.Snapshot(ctx, fx, "b"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("queued capture did not respect cancellation", err)
	}
	close(release)
	b, err := s.Snapshot(t.Context(), fx, "b")
	if err != nil || string(b) != "b" {
		t.Fatal("expected fresh target image", err)
	}
	streamWait(t, func() bool { return s.Status().Seq > 0 })
	if _, frame := s.Latest(0); string(frame) != "a" {
		t.Fatal("snapshot leaked into stream")
	}
}

func TestStreamInvalidRequest(t *testing.T) {
	var s windowStream
	defer s.Stop()
	fx := streamFixture(func(context.Context, string) ([]byte, error) { t.Error("unexpected capture"); return nil, nil })
	for _, spec := range []struct {
		id  string
		fps int
	}{{"a", 0}, {"a", 6}, {"", 2}, {"unknown", 1}, {"shell", 3}} {
		if err := s.Start(t.Context(), fx, spec.id, spec.fps); err == nil {
			t.Fatal(spec)
		}
	}
	started := make(chan struct{})
	release := make(chan struct{})
	check := fx.windows
	fx.windows = func() ([]Window, error) { close(started); <-release; return check() }
	result := make(chan error, 1)
	go func() { result <- s.Start(t.Context(), fx, "a", 3) }()
	<-started
	s.Stop()
	close(release)
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("stop while selecting failed", err)
	}
}

func TestStreamConcurrentControls(t *testing.T) {
	var s windowStream
	fx := streamFixture(func(context.Context, string) ([]byte, error) { return []byte("sample"), nil })
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = s.Start(t.Context(), fx, "a", 3)
				_, _ = s.Latest(s.Status().Seq)
				s.Stop()
			}
		}()
	}
	wg.Wait()
	if s.Status().Active {
		t.Fatal("stream active after final stop")
	}
}

func TestStreamRejectsChangedTitle(t *testing.T) {
	var s windowStream
	defer s.Stop()
	var renamed atomic.Bool
	fx := streamFixture(func(ctx context.Context, id string) ([]byte, error) {
		current := Window{ID: id, Title: "Document", App: "editor.exe"}
		if renamed.Load() {
			current.Title = "Other tab"
		}
		return []byte("pixels"), checkSelection(ctx, current)
	})
	if s.startSelected(t.Context(), fx, "a", "Previous tab", 5) == nil {
		t.Fatal("accepted stale selection")
	}
	if err := s.Start(t.Context(), fx, "a", 5); err != nil {
		t.Fatal(err)
	}
	streamWait(t, func() bool { return s.Status().Seq > 0 })
	renamed.Store(true)
	streamWait(t, func() bool { return !s.Status().Active })
	if info, data := s.Latest(0); data != nil || info.Title != "" || info.Error == "" {
		t.Fatal("failed to revoke frame", info)
	}
}

func TestOnlyStatusRenewsCapture(t *testing.T) {
	s := service{ctx: t.Context()}
	now := time.Now()
	s.last.Store(now.Add(-91 * time.Second).Unix())
	if _, err := s.dispatch(t.Context(), "frame", request{}); err != nil || !s.expired(now) {
		t.Fatal("frame renewed capture", err)
	}
	if _, err := s.dispatch(t.Context(), "status", request{}); err != nil || s.expired(now.Add(time.Minute)) || !s.expired(now.Add(92*time.Second)) {
		t.Fatal("invalid status lifetime", err)
	}
}
