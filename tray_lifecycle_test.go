package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A fake UI and fake persistence keep tests away from the real desktop,
// microphone, registry and user's startup preferences.
func trayFixture(t *testing.T) *service {
	t.Helper()
	ctx, quit := context.WithCancel(t.Context())
	t.Cleanup(quit)
	s := &service{ctx: ctx, quit: quit, host: "127.0.0.1:9999", token: secret()}
	s.trayAvailable.Store(true)
	s.last.Store(time.Now().Unix())
	s.launchUI = func(string) error { return nil }
	s.saveTray = func(bool, bool) error { return nil }
	return s
}

func fakeTrayVoice(t *testing.T, s *service) *conversation {
	t.Helper()
	ctx, cancel := context.WithCancel(s.ctx)
	t.Cleanup(cancel)
	v := &conversation{ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan voiceEvent, 4)}
	s.assistant.current = v
	s.assistant.state = voiceStatus{Active: true, Phase: "Listening", Vendor: "offline"}
	go s.assistant.run(v, func(ctx context.Context, _ func(string, string)) error {
		<-ctx.Done()
		return ctx.Err()
	}, ctx.Done())
	return v
}

func trayStatus(t *testing.T, s *service) map[string]any {
	t.Helper()
	r, err := s.dispatch(t.Context(), "status", request{})
	if err != nil {
		t.Fatal(err)
	}
	return r.(map[string]any)
}

func TestTrayDetachAndReload(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		available, enabled, keep bool
	}{
		{"default close", true, false, false},
		{"enabled", true, true, true},
		{"tray unavailable", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := trayFixture(t)
			s.trayAvailable.Store(tc.available)
			s.closeToTray.Store(tc.enabled)
			v := fakeTrayVoice(t, s)
			if _, err := s.dispatch(t.Context(), "detach", request{}); err != nil {
				t.Fatal(err)
			}
			if (v.ctx.Err() == nil) != tc.keep {
				t.Fatal("unexpected microphone state after close")
			}
			if !tc.keep {
				awaitVoice(t, v.done)
			}
			got := trayStatus(t, s)
			if got["assistant"].(voiceStatus).Active != tc.keep || s.detached.Load() {
				t.Fatal("reload changed capture or left console detached")
			}
			s.trayAction("pause")
			awaitVoice(t, v.done)
			if s.ctx.Err() != nil {
				t.Fatal("pause closed the service")
			}
		})
	}
}

func TestTraySettingsRestoreAndQuit(t *testing.T) {
	s := trayFixture(t)
	s.closeToTray.Store(true)
	if _, err := s.dispatch(t.Context(), "detach", request{}); err != nil {
		t.Fatal(err)
	}
	opened := make(chan string, 1)
	s.launchUI = func(url string) error { opened <- url; return nil }
	s.trayAction("settings")
	if awaitVoice(t, opened) != "http://"+s.host+"/#"+s.token {
		t.Fatal("incorrect console URL")
	}
	if trayStatus(t, s)["openSettings"] != true || trayStatus(t, s)["openSettings"] != false {
		t.Fatal("lost or repeated settings request")
	}
	v := fakeTrayVoice(t, s)
	s.trayAction("quit")
	awaitVoice(t, v.done)
	awaitVoice(t, s.ctx.Done())
	if _, err := s.dispatch(t.Context(), "status", request{}); err == nil {
		t.Fatal("quit allowed reattachment")
	}
}

func TestTrayLockRequiresManualResume(t *testing.T) {
	s := trayFixture(t)
	s.closeToTray.Store(true)
	v := fakeTrayVoice(t, s)
	s.trayAction("lock")
	awaitVoice(t, v.done)
	if trayStatus(t, s)["locked"] != true {
		t.Fatal("missing lock status")
	}
	if _, err := s.dispatch(t.Context(), "assistant", request{Enabled: true}); err == nil {
		t.Fatal("allowed listening while locked")
	}
	s.trayAction("unlock")
	if got := trayStatus(t, s); got["locked"] != false || got["assistant"].(voiceStatus).Active {
		t.Fatal("unexpected automatic resume")
	}
}

func TestTrayPreferences(t *testing.T) {
	s := trayFixture(t)
	prefs := request{CloseToTray: true, StartAtLogin: true}
	s.saveTray = func(bool, bool) error { return errors.New("denied") }
	if _, err := s.dispatch(t.Context(), "tray", prefs); err == nil {
		t.Fatal("persistence failure not reported")
	}
	if got := trayStatus(t, s); got["closeToTray"] != false || got["startAtLogin"] != false {
		t.Fatal("failed save changed preferences")
	}
	var closeEnabled, loginEnabled bool
	s.saveTray = func(c, l bool) error { closeEnabled, loginEnabled = c, l; return nil }
	if _, err := s.dispatch(t.Context(), "tray", prefs); err != nil {
		t.Fatal(err)
	}
	if !closeEnabled || !loginEnabled {
		t.Fatal("preferences not saved")
	}
	if got := trayStatus(t, s); got["closeToTray"] != true || got["startAtLogin"] != true || got["assistant"].(voiceStatus).Active {
		t.Fatal("unexpected tray state after save")
	}
}

func TestTrayControllerFailure(t *testing.T) {
	s := trayFixture(t)
	s.closeToTray.Store(true)
	v := fakeTrayVoice(t, s)
	if s.expireController(time.Now().Add(91*time.Second)) || s.ctx.Err() != nil {
		t.Fatal("lost background service on browser crash")
	}
	awaitVoice(t, v.done)
	if !s.resident.Load() || !s.detached.Load() {
		t.Fatal("crash did not transfer ownership to tray")
	}
	s.trayAction("lost")
	awaitVoice(t, s.ctx.Done())
	if s.trayAvailable.Load() || s.resident.Load() {
		t.Fatal("orphaned service after tray failure")
	}
}
