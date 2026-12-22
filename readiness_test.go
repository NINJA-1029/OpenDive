//go:build go1.25

package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadyTiming(t *testing.T) {
	for _, mode := range []string{"fast", "redirect", "busy", "cancel", "popup"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old, probe, sub := activeDisplay, probeTarget, subscribeWindow
				defer func() { activeDisplay, probeTarget, subscribeWindow = old, probe, sub }()
				subscribeWindow = func(string, chan<- struct{}) func() { return func() {} }
				start := time.Now()
				before := desktopState{focus: "browser"}
				activeDisplay = func() (desktopState, error) {
					if mode == "popup" {
						return desktopState{focus: "popup"}, nil
					}
					if mode == "redirect" && time.Since(start) < 300*time.Millisecond {
						return desktopState{focus: "browser", title: "loading"}, nil
					}
					return before, nil
				}
				probeTarget = func(context.Context, desktopState) bool {
					return mode != "busy" && (mode != "redirect" || time.Since(start) > 400*time.Millisecond)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if mode == "cancel" {
					time.AfterFunc(time.Millisecond, cancel)
				}
				_, e := afterStep(ctx, before, Action{}, func() bool { return true })
				elapsed := time.Since(start)
				t.Log(elapsed, e)
				want := map[string]error{"busy": busyTarget, "cancel": context.Canceled, "popup": staleDesktop}[mode]
				if !errors.Is(e, want) || mode == "fast" && elapsed > 150*time.Millisecond || mode == "redirect" && elapsed < 400*time.Millisecond {
					t.Fatal(e, elapsed)
				}
			})
		})
	}
}
