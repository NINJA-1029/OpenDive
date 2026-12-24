package main

import (
	"context"
	"errors"
	"time"
)

var exportTimeout = errors.New("Export status unconfirmed. Keep the export window in front and try again.")

func (s *service) awaitExport(parent context.Context, id string) (observation, error) {
	if id == "primary" {
		id = ""
	}
	g := s.access.read()
	if !g.Window || !s.safeScreen() || id == "" && !g.session {
		return observation{}, needAccess
	}
	src, err := readSourceNow(id)
	if err != nil || src.ID == "" || id != "" && src.ID != id {
		return observation{}, noReading
	}
	events := make(chan struct{}, 1)
	unsubscribe := subscribeWindow(src.ID, events)
	defer unsubscribe()
	ctx, cancel := context.WithTimeout(parent, 40*time.Second)
	defer cancel()
	return watchExport(ctx, events, func() (observation, error) {
		now, err := readSourceNow(src.ID)
		if err != nil || now != src || g != s.access.read() {
			return observation{}, needAccess
		}
		o, e := s.readLocal(ctx, src.ID, readQuery{Kind: "export"})
		if e != nil {
			return observation{}, e
		}
		now, err = readSourceNow(src.ID)
		if err != nil || now != src || g != s.access.read() {
			return observation{}, needAccess
		}
		return o, nil
	})
}

// Events are hints only. Confirm a terminal outcome twice at the same
// bounds, even if accessibility events are lost or arrive out of order.
func watchExport(ctx context.Context, events <-chan struct{}, read func() (observation, error)) (observation, error) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	var prior observation
	var last, burst time.Time
	for {
		select {
		case <-ctx.Done():
			return observation{}, exportTimeout
		case <-events:
			if last.IsZero() || prior.State != "" {
				continue
			}
			if burst.IsZero() {
				burst = time.Now()
			}
			if time.Since(burst) < 800*time.Millisecond {
				timer.Reset(max(time.Until(last.Add(time.Second)), min(250*time.Millisecond, time.Until(burst.Add(800*time.Millisecond)))))
			}
			continue
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return observation{}, exportTimeout
		}
		o, e := read()
		if ctx.Err() != nil {
			return observation{}, exportTimeout
		}
		if e != nil && !errors.Is(e, noReading) {
			return observation{}, e
		}
		burst = time.Time{}
		last = time.Now()
		if e == nil && (o.State == "complete" || o.State == "failed") {
			if prior == o {
				return o, nil
			}
			prior = o
			timer.Reset(400 * time.Millisecond)
		} else {
			prior = observation{}
			timer.Reset(3 * time.Second)
		}
	}
}
