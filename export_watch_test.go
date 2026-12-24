//go:build go1.25

package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestExportTrace(t *testing.T) {
	for _, outcome := range []string{"complete", "failed"} {
		for _, eventsPresent := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				s := readFixture(t)
				sub, pixels := subscribeWindow, readPixels
				defer func() { subscribeWindow = sub; readPixels = pixels }()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				released := false
				subscribeWindow = func(_ string, ch chan<- struct{}) func() {
					if eventsPresent {
						go func() {
							for {
								select {
								case <-ctx.Done():
									return
								case <-time.After(50 * time.Millisecond):
									select {
									case ch <- struct{}{}:
									default:
									}
								}
							}
						}()
					}
					return func() { released = true; cancel() }
				}
				reads, grabs, remote := 0, 0, 0
				s.raw.plan = func(context.Context, Provider, string, []byte, []Action) (Action, error) {
					remote++
					return Action{}, nil
				}
				readPixels = func(context.Context, readSource, readQuery, []int) (observation, error) {
					grabs++
					return observation{}, noReading
				}
				inspectControls = func(context.Context, readSource, readQuery) (observation, error) {
					reads++
					state := "working"
					if time.Since(start) >= 5*time.Second {
						state = outcome
					}
					return observation{State: state, Method: "UIA"}, nil
				}
				o, err := s.awaitExport(ctx, "")
				delay := time.Since(start) - 5*time.Second
				if err != nil || o.State != outcome || !released || grabs != 0 || remote != 0 || delay > 3500*time.Millisecond || reads > 9 {
					t.Fatal(o, err, released, reads, delay)
				}
				t.Logf("%s events=%t delay=%s reads=%d captures=%d remote=%d", outcome, eventsPresent, delay, reads, grabs, remote)
			})
		}
	}
}
