//go:build audiohardware

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Real Windows recognition and playback, with no desktop, provider or transcript
// sink. Timings measure software callbacks only. See the hardware test procedure
// for the prompts and for measuring actual sound onset and silence.
func TestAudioHardware(t *testing.T) {
	const sky = "The sky is blue above a broad green valley. White clouds drift slowly across the horizon. The morning light catches the mountains in the distance. A small flock of birds flies above the hills. The clouds change shape as they pass the trees and the light slowly warms the valley below."
	const sea = "The sea is blue and the waves roll gently toward the shore."
	type mark struct {
		name      string
		at, onset time.Time
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	events := make(chan mark, 32)
	emit := func(name string, onset time.Time) {
		select {
		case events <- mark{name, time.Now(), onset}:
		case <-ctx.Done():
		}
	}
	note := func(name string) { emit(name, time.Time{}) }
	recognize := func(ctx context.Context, send func(string, string)) error {
		var onset time.Time
		return conversationSpeech(ctx, func(kind, text string) {
			switch kind {
			case "ready":
				note("ready")
			case "start":
				onset = time.Now()
			case "empty", "rejected", "uncertain":
				onset = time.Time{}
			case "final":
				if q, ok := wakeCommand(text); ok {
					switch normalizedSpeech(q) {
					case "describe the sky":
						emit("sky_final", onset)
					case "actually describe the sea":
						emit("sea_final", onset)
					}
				}
				onset = time.Time{}
			}
			send(kind, text)
		})
	}
	play, playbackDone := newPlayback(ctx)
	v := &conversation{
		ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan voiceEvent, 32),
		settle: 350 * time.Millisecond, publish: func(string, string) {},
		act: func(context.Context, Action, voiceFocus) error {
			note("unexpected_action")
			return context.Canceled
		},
		answer: func(_ context.Context, q, prior string) (string, error) {
			switch normalizedSpeech(q) {
			case "describe the sky":
				if prior == "" {
					return sky, nil
				}
			case "actually describe the sea":
				if strings.Contains(normalizedSpeech(prior), "describe the sky") {
					return sea, nil
				}
			}
			note("unexpected_question_or_context")
			return "", context.Canceled
		},
		say: func(turn context.Context, reply string) error {
			switch reply {
			case sky:
				note("sky_dispatch")
				err := play(turn, sky)
				if errors.Is(err, context.Canceled) && turn.Err() != nil {
					note("sky_stopped")
				} else {
					note("sky_not_interrupted")
				}
				return err
			case sea:
				note("sea_dispatch")
				err := play(turn, sea)
				if err == nil {
					note("sea_finished")
				} else {
					note("sea_playback_failed")
				}
				return err
			default:
				note("unexpected_reply")
				return context.Canceled
			}
		},
	}
	c := &companion{current: v}
	go c.run(v, recognize, playbackDone)
	defer func() {
		cancel()
		select {
		case <-v.done:
		case <-time.After(5 * time.Second):
			t.Error("audio workers failed to exit")
		}
	}()

	// Recognition may finish before or after playback cancellation completes.
	// Match the stop to this particular correction's SpeechDetected event.
	seen := map[string]mark{}
	var quiet <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			t.Fatal("recognition ended or hardware session timed out")
		case <-quiet:
			return
		case e := <-events:
			t.Logf("%s +%v", e.name, e.at.Sub(started).Round(time.Millisecond))
			if _, duplicate := seen[e.name]; duplicate {
				t.Fatal("repeated event, check for echo or stale reply")
			}
			seen[e.name] = e
			switch e.name {
			case "ready":
			case "sky_final":
				if seen["ready"].at.IsZero() {
					t.Fatal("recognizer not ready")
				}
			case "sky_dispatch", "sea_dispatch":
				turn := strings.TrimSuffix(e.name, "_dispatch")
				final := seen[turn+"_final"].at
				if final.IsZero() {
					t.Fatal("reply without matching prompt")
				}
				t.Logf("%s final_to_dispatch=%v", turn, e.at.Sub(final).Round(time.Millisecond))
			case "sky_stopped", "sea_final":
				dispatch := seen["sky_dispatch"].at
				if dispatch.IsZero() {
					t.Fatal("correction before first playback")
				}
				stop, onset := seen["sky_stopped"].at, seen["sea_final"].onset
				if !seen["sea_final"].at.IsZero() && (onset.IsZero() || onset.Sub(dispatch) < 2*time.Second) {
					t.Fatal("missing onset or premature interruption, check for echo")
				}
				if !stop.IsZero() && !onset.IsZero() {
					if stop.Before(onset) {
						t.Fatal("playback stopped before correction, check for echo")
					}
					t.Logf("detected_to_playback_stop=%v", stop.Sub(onset).Round(time.Millisecond))
				}
			case "sea_finished":
				if seen["sky_stopped"].at.IsZero() || seen["sea_dispatch"].at.IsZero() {
					t.Fatal("correction completed without a verified interruption")
				}
				quiet = time.After(3 * time.Second)
			default:
				t.Fatal("unexpected audio or action event")
			}
		}
	}
}
