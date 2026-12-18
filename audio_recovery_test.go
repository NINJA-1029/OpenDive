//go:build go1.25

package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// Drive the real supervisor and turn loop, replacing only device and model I/O.
// A delayed result is released after a fresh session has started listening.
func TestAudioSessionRecovery(t *testing.T) {
	for _, fault := range []string{"access denied", "lost during playback", "lost during generation"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var c companion
				var spoken []string
				var playing context.Context
				release := make(chan struct{})
				fail := make(chan struct{})
				start := func(fresh bool) *conversation {
					ctx, cancel := context.WithCancel(t.Context())
					v := &conversation{ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan voiceEvent, 8), settle: time.Millisecond,
						act: func(context.Context, Action, voiceFocus) error { t.Error("stale action executed"); return nil },
						answer: func(_ context.Context, q, prior string) (string, error) {
							if prior != "" {
								t.Error("context crossed sessions")
							}
							if fresh {
								if q != "describe snow" {
									t.Errorf("unexpected question %q", q)
								}
								return "White", nil
							}
							if fault == "lost during generation" {
								<-release
								return "obsolete", nil
							}
							return "Blue", nil
						},
						say: func(ctx context.Context, text string) error {
							playing = ctx
							spoken = append(spoken, text)
							<-ctx.Done()
							return ctx.Err()
						},
					}
					v.publish = func(phase, text string) { c.update(v, phase, text) }
					c.current = v
					c.state = voiceStatus{Active: true, Phase: "Starting"}
					recognize := func(ctx context.Context, emit func(string, string)) error {
						if fresh {
							emit("ready", "")
							<-ctx.Done()
							return ctx.Err()
						}
						if fault != "access denied" {
							emit("ready", "")
							emit("final", "OpenDive describe the sky")
							<-fail
						}
						return errors.New(fault)
					}
					go c.run(v, recognize, ctx.Done())
					return v
				}
				old := start(false)
				time.Sleep(2 * old.settle)
				synctest.Wait()
				wantAudio := 0
				if fault == "lost during playback" {
					wantAudio = 1
				}
				if len(spoken) != wantAudio || (wantAudio == 1 && spoken[0] != "Blue") {
					t.Fatalf("before fault: %q", spoken)
				}
				if fault == "lost during generation" && c.status().Phase != "Thinking" {
					t.Fatal("provider never started")
				}
				close(fail)
				awaitVoice(t, old.done)
				synctest.Wait()
				if state := c.status(); state.Active || state.Reply == "" || old.ctx.Err() == nil {
					t.Fatal("failed session still live", state)
				}
				if playing != nil && playing.Err() == nil {
					t.Fatal("microphone failure left old playback running")
				}
				next := start(true)
				synctest.Wait()
				close(release)
				old.send(voiceEvent{kind: "final", text: "open calculator"})
				c.update(old, "Speaking", "obsolete")
				synctest.Wait()
				if state := c.status(); !state.Active || state.Phase != "Listening" || state.Reply != "" || len(spoken) != wantAudio {
					t.Fatal("stale session resurfaced", state, spoken)
				}
				next.send(voiceEvent{kind: "final", text: "OpenDive describe snow"})
				time.Sleep(2 * next.settle)
				synctest.Wait()
				if len(spoken) != wantAudio+1 || spoken[wantAudio] != "White" {
					t.Fatal("recovery failed", spoken)
				}
				awaitVoice(t, c.stop())
			})
		})
	}
}
