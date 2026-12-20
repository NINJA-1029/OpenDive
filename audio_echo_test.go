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
