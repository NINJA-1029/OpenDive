package main

import (
	"context"
	"testing"
	"time"
)

func TestIslandReviewAndStopBarrier(t *testing.T) {
	s := trayFixture(t)
	s.detached.Store(true)
	s.resident.Store(true)
	s.access = &accessControl{}
	entered, finish := make(chan struct{}), make(chan struct{})
	s.app.fx = s.guardEffects(effects{act: func(ctx context.Context, id, mode string, a Action) error {
		close(entered)
		<-ctx.Done()
		<-finish
		return ctx.Err()
	}})
	run := func(m islandMessage) (any, error) { return s.islandCall(t.Context(), m) }
	if _, err := run(islandMessage{Op: "access", Input: true}); err != nil {
		t.Fatal(err)
	}
	g := s.access.read()
	if !g.Input || g.Mic || g.Window || g.Text || g.Pixels || g.MCP {
		t.Fatal("permissions widened")
	}
	epoch := s.stopEpoch.Load()
	start := islandMessage{Op: "start", Goal: "open https://example.com", Epoch: epoch}
	r, err := run(start)
	if err != nil {
		t.Fatal(err)
	}
	review := r.(reply)
	if review.Phase != "approve" || review.Ticket == "" {
		t.Fatal("missing review")
	}
	if _, err = run(islandMessage{Op: "advance", Ticket: "fake", Epoch: epoch}); err == nil {
		t.Fatal("accepted invalid ticket")
	}
	actionDone := make(chan error, 1)
	go func() {
		_, err := run(islandMessage{Op: "advance", Ticket: review.Ticket, Epoch: epoch})
		actionDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("approved action not started")
	}
	stopped := make(chan error, 1)
	go func() { _, err := run(islandMessage{Op: "stop"}); stopped <- err }()
	select {
	case <-stopped:
		t.Fatal("stop acknowledged during execution")
	case <-time.After(80 * time.Millisecond):
	}
	close(finish)
	if err := <-actionDone; err == nil {
		t.Fatal("cancelled action reported success")
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("stop stalled")
	}
	if _, err = run(start); err == nil {
		t.Fatal("pre-stop request restarted")
	}
	if s.access.read().Input {
		t.Fatal("detached grant retained")
	}
}

func TestIslandRejectsForeignMessage(t *testing.T) {
	if _, ok := decodeIsland(`{"op":"access","key":"wrong","input":true}`, "expected"); ok {
		t.Fatal("foreign command")
	}
	if m, ok := decodeIsland(`{"op":"stop","key":"expected","seq":1}`, "expected"); !ok || m.Op != "stop" {
		t.Fatal("stop rejected")
	}
}
