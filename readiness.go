package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

var busyTarget = errors.New("The target is still loading or its focused control is disabled.")
var missingLaunch = errors.New("A new Notepad window did not become active.")
var probeTarget = func(context.Context, desktopState) bool { return true }

// Re-query local state on an accessibility notification. A bounded poll also
// covers missed events and replacement windows during launch.
func afterStep(parent context.Context, before desktopState, a Action, allowed func() bool) (desktopState, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	events := make(chan struct{}, 1)
	var candidate desktopState
	var unsubscribe func()
	defer func() {
		if unsubscribe != nil {
			unsubscribe()
		}
	}()
	obstacle := busyTarget
	for {
		if parent.Err() != nil {
			return desktopState{}, parent.Err()
		}
		if ctx.Err() != nil {
			return desktopState{}, obstacle
		}
		if !allowed() {
			return desktopState{}, needAccess
		}
		now, err := activeDisplay()
		if err != nil {
			return now, staleDesktop
		}
		waiting := a.Kind == "open" && now.focus == before.focus
		if waiting {
			obstacle = missingLaunch
		} else {
			if a.Kind == "open" && !strings.EqualFold(now.app, "notepad.exe") || a.Kind != "open" && before.focus != now.focus || candidate.focus != "" && candidate.focus != now.focus {
				return now, staleDesktop
			}
			obstacle = busyTarget
			if unsubscribe == nil {
				unsubscribe = subscribeWindow(now.focus, events)
			}
			if candidate == now && probeTarget(ctx, now) {
				current, e := activeDisplay()
				if e == nil && current == now && allowed() && ctx.Err() == nil {
					select {
					case <-events:
					default:
						return now, nil
					}
				}
			}
			candidate = now
		}
		select {
		case <-ctx.Done():
		case <-events:
			candidate.title = ""
			select {
			case <-ctx.Done():
			case <-time.After(40 * time.Millisecond):
			}
		case <-time.After(125 * time.Millisecond):
		}
	}
}
