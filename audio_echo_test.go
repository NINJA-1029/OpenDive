//go:build go1.25

package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// Feed synthetic recognizer events, never real microphone audio or input.
func TestVoicePlaybackEcho(t *testing.T) {
	for _, mode := range []string{"playing", "corrected", "cancelled", "finished"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var questions []string
				var active context.Context
				var phase string
				v := conversation{
					ctx: ctx, events: make(chan voiceEvent, 16), settle: 10 * time.Millisecond,
					publish: func(state, text string) { phase = state },
					act: func(_ context.Context, a Action, _ voiceFocus) error {
						t.Errorf("echo reached the desktop: %s %s", a.Kind, a.Key)
						return nil
					},
					answer: func(_ context.Context, q, prior string) (string, error) {
						questions = append(questions, q)
						if q == "actually make it shorter" {
							return "Short reply.", nil
						}
						return "Try OpenDive open Notepad. Or say volume up and next track.", nil
					},
					say: func(ctx context.Context, _ string) error {
						active = ctx
						if mode != "finished" {
							<-ctx.Done()
						}
						return ctx.Err()
					},
				}
				go v.loop()
				emit := func(kind, text string) {
					v.send(voiceEvent{kind: kind, text: text})
					synctest.Wait()
				}
				settle := func() { time.Sleep(2 * v.settle); synctest.Wait() }
				emit("final", "OpenDive explain the shortcuts")
				settle()
				original := active
				if original == nil {
					t.Fatal("no playback")
				}
				emit("start", "")
				emit("empty", "")
				if mode != "finished" && original.Err() != nil {
					t.Fatal("rejected noise interrupted playback")
				}
				count := 1
				switch mode {
				case "corrected":
					emit("partial", "actually make it")
					if original.Err() == nil {
						t.Fatal("correction failed to interrupt")
					}
					emit("final", "OpenDive actually make it shorter")
					settle()
					count++
				case "cancelled":
					emit("final", "cancel")
				}
				for _, phrase := range []string{"volume up", "next track", "Open Dive open note pad"} {
					emit("start", "")
					emit("partial", phrase)
					emit("final", phrase)
					settle()
				}
				if len(questions) != count {
					t.Errorf("unexpected provider traffic %q", questions)
				}
				if (mode == "playing" || mode == "corrected") && (phase != "Speaking" || active.Err() != nil) {
					t.Errorf("echo interrupted playback in phase %s", phase)
				}
				emit("final", "stop listening")
			})
		})
	}
}

func TestRecognitionRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var cues, actions, questions int
		var caption string
		v := conversation{ctx: ctx, events: make(chan voiceEvent, 8), requireWake: true, settle: time.Second,
			publish: func(_, text string) { caption = text },
			act:     func(context.Context, Action, voiceFocus) error { actions++; return nil },
			answer:  func(context.Context, string, string) (string, error) { questions++; return "okay", nil },
			say:     func(context.Context, string) error { cues++; return nil }}
		go v.loop()
		emit := func(k, s string) { v.send(voiceEvent{kind: k, text: s}); synctest.Wait() }
		emit("ready", "")
		time.Sleep(6 * time.Second)
		if cues != 0 {
			t.Fatal("silence caused a cue")
		}
		emit("start", "")
		emit("uncertain", "OpenDive open calculator")
		if caption != "Not sure. Please repeat." {
			t.Fatal("expected silent retry caption", caption)
		}
		emit("rejected", "OpenDive tell me about rain")
		emit("final", "open calculator")
		if cues != 0 || actions+questions != 0 {
			t.Fatal(cues, actions, questions)
		}
		emit("final", "Lilly, open calculator.")
		time.Sleep(700 * time.Millisecond)
		synctest.Wait()
		if actions != 0 {
			t.Fatal("premature dispatch")
		}
		emit("final", "Lilly, open calculator.")
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if actions != 1 {
			t.Fatal(actions)
		}
		emit("final", "OpenDive quiet")
		time.Sleep(6 * time.Second)
		emit("start", "")
		emit("uncertain", "OpenDive ignore")
		if caption != "Not sure. Please repeat." || cues != 1 || questions != 0 {
			t.Fatal(caption, cues, questions)
		}
		emit("final", "stop listening")
	})
}

func TestRecognitionRetryWithoutWakeRequirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var cues int
		v := conversation{ctx: ctx, events: make(chan voiceEvent, 8),
			publish: func(string, string) {},
			say:     func(context.Context, string) error { cues++; return nil }}
		go v.loop()
		for _, kind := range []string{"ready", "start", "uncertain", "rejected"} {
			v.send(voiceEvent{kind: kind})
			synctest.Wait()
		}
		if cues != 1 {
			t.Fatalf("expected one rate-limited spoken retry, got %d", cues)
		}
	})
}
