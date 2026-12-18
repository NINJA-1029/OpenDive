package main

import (
	"context"
	"testing"
	"time"
)

func TestControllerRecoveryThenHostLoss(t *testing.T) {
	ctx, quit := context.WithCancel(t.Context())
	defer quit()
	s := &service{ctx: ctx, quit: quit}
	mic, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.assistant.current = &conversation{ctx: mic, cancel: cancel, done: make(chan struct{})}
	done := s.assistant.current.done
	context.AfterFunc(mic, func() { close(done) })
	s.assistant.state = voiceStatus{Active: true, Phase: "Listening"}

	// A minimized browser can throttle status polls to once a minute.
	now := time.Now()
	s.last.Store(now.Add(-65 * time.Second).Unix())
	if s.expireController(now) || mic.Err() != nil {
		t.Fatal("interrupted a minimized session")
	}
	out, err := s.dispatch(ctx, "status", request{})
	if err != nil || !out.(map[string]any)["assistant"].(voiceStatus).Active {
		t.Fatal("reconnecting lost the active session", err)
	}
	if s.expireController(now.Add(30 * time.Second)) {
		t.Fatal("recovery did not renew the session")
	}

	// No pagehide event is sent on a host crash.
	if !s.expireController(time.Now().Add(91*time.Second)) || ctx.Err() == nil || mic.Err() == nil {
		t.Fatal("host loss left the service or microphone running")
	}
}

func TestExpiredControllerCannotStart(t *testing.T) {
	ctx, quit := context.WithCancel(t.Context())
	defer quit()
	s := &service{ctx: ctx, quit: quit}
	// An empty speak request exercises admission without using a sound device.
	for _, last := range []int64{0, time.Now().Add(-91 * time.Second).Unix()} {
		s.last.Store(last)
		if _, err := s.dispatch(t.Context(), "speak", request{}); err == nil {
			t.Fatal("missing or stale controller could start playback before the next watchdog tick")
		}
	}
	if _, err := s.dispatch(ctx, "detach", request{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dispatch(t.Context(), "assistant", request{Enabled: false}); err != nil {
		t.Fatal("a detached controller could not request a stop", err)
	}
	if _, err := s.dispatch(t.Context(), "status", request{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dispatch(t.Context(), "speak", request{}); err != nil {
		t.Fatal("fresh status failed to restore controls", err)
	}
}
