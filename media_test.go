package main

import (
	"context"
	"testing"
)

func TestVoicePlaybackIsDirectional(t *testing.T) {
	for _, tc := range []struct{ phrase, want string }{
		{"pause music", "pause"},
		{"OpenDive please resume music", "play"},
		{"toggle playback", "toggle"},
		{"play pause", "toggle"},
	} {
		t.Run(tc.phrase, func(t *testing.T) {
			calls := 0
			v := conversation{act: func(_ context.Context, a Action, _ voiceFocus) error {
				calls++
				if a.Kind != "media" || a.Key != tc.want {
					t.Fatalf("got %q %q, want media %q", a.Kind, a.Key, tc.want)
				}
				return nil
			}}
			v.respond(t.Context(), tc.phrase, "", voiceFocus{})
			if calls != 1 {
				t.Fatalf("expected one local action, got %d", calls)
			}
		})
	}
}

func TestRepeatedPlaybackRequests(t *testing.T) {
	for _, tc := range []struct{ key, initial, target string }{
		{"pause", "Playing", "Paused"},
		{"play", "Paused", "Playing"},
		{"play", "Stopped", "Playing"},
	} {
		t.Run(tc.key+"_"+tc.initial, func(t *testing.T) {
			// Only the requested direction is supported. After transition
			// the session no longer offers that operation.
			op, err := mediaDecision(tc.key, tc.initial, tc.key == "play", tc.key == "pause")
			if err != nil || op != tc.key {
				t.Fatalf("first request returned %q, %v", op, err)
			}
			for _, supported := range []bool{false, true} {
				op, err = mediaDecision(tc.key, tc.target, supported, supported)
				if err != nil || op != "" {
					t.Fatalf("repeat request returned %q, %v", op, err)
				}
			}
		})
	}
	if op, err := mediaDecision("pause", "Stopped", true, true); err != nil || op != "" {
		t.Fatalf("pausing a stopped player returned %q, %v", op, err)
	}
}

func TestPlaybackNeverFallsBackToToggle(t *testing.T) {
	reject := func(key, state string, play, pause bool) {
		t.Helper()
		if op, err := mediaDecision(key, state, play, pause); err == nil || op != "" {
			t.Errorf("%q in %q returned %q, %v", key, state, op, err)
		}
	}
	for _, state := range []string{"", "Unknown", "Changing", "Closed", "Opened", "invalid"} {
		reject("play", state, true, true)
		reject("pause", state, true, true)
	}
	reject("pause", "Playing", true, false)
	reject("play", "Paused", false, true)
	reject("play", "Stopped", false, true)
	reject("invalid", "Playing", true, true)
}
