//go:build go1.25

package main

import (
	"testing"
	"testing/synctest"
	"time"
)

// Exercise the actual reload timer. The old close callback must not
// terminate a new connection or shorten the next close's grace period.
func TestControllerReloadGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := trayFixture(t)
		detach := func() {
			if _, err := s.dispatch(t.Context(), "detach", request{}); err != nil {
				t.Fatal(err)
			}
		}
		detach()
		time.Sleep(3 * time.Second)
		trayStatus(t, s)
		detach()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if s.ctx.Err() != nil {
			t.Fatal("stale timer terminated the next session")
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if s.ctx.Err() == nil {
			t.Fatal("closed console left service running")
		}
	})
}

// A browser can reattach while Windows is locking. Either event may
// arrive first, but no ordering may restore capture.
func TestControllerLockDuringReattach(t *testing.T) {
	s := trayFixture(t)
	s.closeToTray.Store(true)
	v := fakeTrayVoice(t, s)
	if _, err := s.dispatch(t.Context(), "detach", request{}); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-gate
		s.trayAction("lock")
	}()
	close(gate)
	trayStatus(t, s)
	awaitVoice(t, done)
	awaitVoice(t, v.done)
	state := trayStatus(t, s)
	if state["locked"] != true || state["assistant"].(voiceStatus).Active || s.detached.Load() || s.resident.Load() {
		t.Fatal("lock and reattach left an inconsistent capture state")
	}
}
