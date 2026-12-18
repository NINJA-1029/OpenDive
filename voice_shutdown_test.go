package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestVoiceStopWaitsForBothWorkers(t *testing.T) {
	for _, op := range []string{"assistant", "stop"} {
		t.Run(op, func(t *testing.T) {
			s := &service{ctx: t.Context()}
			ctx, cancel := context.WithCancel(s.ctx)
			defer cancel()
			v := &conversation{ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan voiceEvent)}
			s.assistant.current = v
			s.assistant.state = voiceStatus{Active: true, Phase: "Listening"}
			releaseCapture := make(chan struct{})
			releasePlayback := make(chan struct{})
			recognize := func(ctx context.Context, _ func(string, string)) error {
				<-ctx.Done()
				select {
				case <-releaseCapture:
				case <-t.Context().Done():
				}
				return ctx.Err()
			}
			go s.assistant.run(v, recognize, releasePlayback)
			result := make(chan error, 1)
			go func() {
				_, err := s.dispatch(s.ctx, op, request{})
				result <- err
			}()
			awaitVoice(t, ctx.Done())
			// A late callback and repeated native stop must keep the same pending session.
			s.assistant.update(v, "Listening", "stale")
			if s.stop(true) != v.done {
				t.Fatal("native stop lost pending workers")
			}
			first, last := releaseCapture, releasePlayback
			if op == "stop" {
				first, last = releasePlayback, releaseCapture
			}
			close(first)
			state := s.assistant.status()
			if !state.Active || state.Phase != "Stopping" || state.Reply != "" {
				t.Fatal("incorrect pending status", state)
			}
			if err := s.startAssistant(request{}); err == nil {
				t.Fatal("restarted before previous session released its workers")
			}
			select {
			case err := <-result:
				t.Fatal("premature stop acknowledgment", err)
			default:
			}
			close(last)
			if err := awaitVoice(t, result); err != nil || s.assistant.status().Active {
				t.Fatal("stop did not complete", err)
			}
		})
	}
}

func TestVoiceStopCallerCanDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := waitForVoiceStop(ctx, make(chan struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal("acknowledged unfinished stop", err)
	}
}

func TestExpiredControllerCancelsSession(t *testing.T) {
	ctx, quit := context.WithCancel(t.Context())
	defer quit()
	s := &service{ctx: ctx, quit: quit}
	// Keep the worker independent of the service so cancellation proves that
	// the controller timeout explicitly stopped the native session.
	voice, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.assistant.current = &conversation{ctx: voice, cancel: cancel, done: make(chan struct{})}
	s.assistant.state = voiceStatus{Active: true, Phase: "Listening"}
	s.last.Store(time.Now().Add(-91 * time.Second).Unix())
	go s.monitor()
	awaitVoice(t, ctx.Done())
	if voice.Err() == nil {
		t.Fatal("controller timeout did not cancel voice")
	}
}
