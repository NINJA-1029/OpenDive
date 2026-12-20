package main

import (
	"testing"
	"time"
)

func TestTrayHandlerLossStopsCapture(t *testing.T) {
	s := trayFixture(t)
	s.closeToTray.Store(true)
	v := fakeTrayVoice(t, s)
	s.trayAction("lost")
	awaitVoice(t, v.done)
	if s.ctx.Err() == nil || s.trayAvailable.Load() || !s.detached.Load() {
		t.Fatal("lost tray allowed the session to continue without lock notifications")
	}
	if _, err := s.dispatch(t.Context(), "status", request{}); err == nil {
		t.Fatal("reattached after the tray worker exited")
	}
}

func TestTrayWatchdogDistinguishesCrashFromDeliberateClose(t *testing.T) {
	for _, deliberate := range []bool{false, true} {
		s := trayFixture(t)
		s.closeToTray.Store(true)
		v := fakeTrayVoice(t, s)
		if deliberate {
			if _, err := s.dispatch(t.Context(), "detach", request{}); err != nil {
				t.Fatal(err)
			}
		}
		s.last.Store(time.Now().Add(-2 * time.Minute).Unix())
		if s.expireController(time.Now()) || !s.resident.Load() || s.ctx.Err() != nil {
			t.Fatal("expected an available tray")
		}
		if (v.ctx.Err() == nil) != deliberate {
			t.Fatal("only an explicit close can keep voice active")
		}
		if !deliberate {
			awaitVoice(t, v.done)
		}
		if trayStatus(t, s)["assistant"].(voiceStatus).Active != deliberate {
			t.Fatal("restoring the console changed the microphone state")
		}
		s.trayAction("quit")
		awaitVoice(t, v.done)
	}
}
