//go:build go1.25

package main

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Fake time lets us test the production follow-up window without shortening it.
func TestVoicePauseWindow(t *testing.T) {
	for _, tc := range []struct {
		name, command           string
		thinking, expired, keep bool
	}{
		{"during playback", "hold on", false, false, true},
		{"quoted control", "OpenDive hold on", false, false, true},
		{"during generation", "stop talking", true, false, true},
		{"expired playback", "pause", false, true, false},
		{"expired generation", "quiet", true, true, false},
		{"cancel", "cancel", true, false, false},
		{"forget", "forget that", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var active context.Context
				var prior string
				var calls int
				var phase string
				reply := "Blue"
				if tc.name == "quoted control" {
					reply = "Blue. OpenDive hold on."
				}
				v := conversation{
					ctx: ctx, events: make(chan voiceEvent, 8), settle: time.Millisecond,
					publish: func(state, text string) {
						phase = state
						if strings.Contains(text, "obsolete") {
							t.Error("late response published")
						}
					},
					answer: func(ctx context.Context, q, previous string) (string, error) {
						calls++
						if q == "describe the sky" && tc.thinking {
							active = ctx
							// Simulate a provider ignoring cancellation.
							time.Sleep(42 * time.Second)
							return "obsolete", nil
						}
						prior = previous
						return reply, nil
					},
					say: func(ctx context.Context, text string) error {
						if text != reply {
							t.Errorf("unexpected playback %q", text)
						}
						active = ctx
						<-ctx.Done()
						return ctx.Err()
					},
				}
				go v.loop()
				emit := func(text string) {
					v.send(voiceEvent{kind: "final", text: text})
					synctest.Wait()
				}
				emit("OpenDive describe the sky")
				time.Sleep(40 * time.Second)
				synctest.Wait()
				if active == nil || active.Err() != nil {
					t.Fatal("turn not active")
				}
				emit(tc.command)
				if active.Err() == nil || phase != "Listening" {
					t.Fatalf("interruption did not stop immediately: %q", phase)
				}
				// The delayed first response arrives while the new answer is playing
				// or while we wait for the original context to expire.
				if tc.expired {
					time.Sleep(6 * time.Second)
				}
				emit("OpenDive make it shorter")
				time.Sleep(3 * time.Second)
				synctest.Wait()
				if calls != 2 || phase != "Speaking" {
					t.Fatalf("calls=%d phase=%q", calls, phase)
				}
				if tc.keep {
					if !strings.Contains(prior, "describe the sky") || (!tc.thinking && !strings.Contains(prior, "Blue")) {
						t.Errorf("lost context %q", prior)
					}
				} else if prior != "" {
					t.Errorf("retained context %q", prior)
				}
				emit("stop listening")
				if active.Err() == nil {
					t.Fatal("session end left playback running")
				}
			})
		})
	}
}

func TestVoicePauseCorrectionAndPrivacy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls []string
		v := conversation{
			ctx: ctx, events: make(chan voiceEvent, 8), settle: time.Millisecond,
			publish: func(string, string) {},
			act:     func(context.Context, Action, voiceFocus) error { t.Error("cancelled action replayed"); return nil },
			answer: func(ctx context.Context, q, prior string) (string, error) {
				calls = append(calls, q+"|"+prior)
				if strings.Contains(q, "describe the sea") {
					<-ctx.Done()
					return "obsolete", nil
				}
				return "Blue", nil
			},
			say: func(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() },
		}
		go v.loop()
		turn := func(phrases ...string) {
			for _, text := range phrases {
				v.send(voiceEvent{kind: "final", text: text})
			}
			time.Sleep(2 * v.settle)
			synctest.Wait()
		}
		turn("open calculator", "pause")
		turn("OpenDive describe the sky")
		turn("OpenDive describe the moon", "OpenDive actually describe the sea")
		turn("pause")
		turn("OpenDive make it shorter")
		turn("OpenDive my password is meadow")
		turn("hold on")
		turn("OpenDive explain clouds")
		turn("stop listening")
		if len(calls) != 4 || calls[0] != "describe the sky|" || !strings.Contains(calls[1], "describe the sea") ||
			!strings.Contains(calls[2], "describe the sea") || strings.Contains(calls[2], "sky") || calls[3] != "explain clouds|" {
			t.Errorf("unexpected model history %q", calls)
		}
	})
}

func TestVoiceDropsExpiredResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var phase string
		v := conversation{
			ctx: ctx, events: make(chan voiceEvent, 8), settle: time.Millisecond,
			publish: func(state, text string) { phase = state },
			answer: func(context.Context, string, string) (string, error) {
				time.Sleep(50 * time.Second)
				return "obsolete", nil
			},
			say: func(context.Context, string) error { t.Error("played expired response"); return nil },
		}
		go v.loop()
		v.send(voiceEvent{kind: "final", text: "OpenDive describe the sky"})
		time.Sleep(46 * time.Second)
		synctest.Wait()
		if phase != "Listening" {
			t.Errorf("provider stalled in %s", phase)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if phase != "Listening" {
			t.Errorf("late response changed phase to %s", phase)
		}
	})
}
