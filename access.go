package main

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

var needAccess = errors.New("Open Access to allow this operation, then try again.")

type permissions struct {
	follow                                bool // Opt-in through the native island only.
	Mic, Window, Input, Text, Pixels, MCP bool
	Displays                              []string
	Private                               string
	Mask                                  []int
}
type grantSet struct {
	permissions
	destination Provider
	until       time.Time
	remembered  bool
	session     bool // Explicit local island approval, held only by this process.
}

func (g *grantSet) validAt(now time.Time) bool {
	return g != nil && (g.session || now.Before(g.until))
}

type accessControl struct {
	check     func(permissions) bool
	workspace workspace
	current   atomic.Pointer[grantSet]
	paused    atomic.Bool
}

func (a *accessControl) read() *grantSet {
	if a == nil {
		return &grantSet{permissions: permissions{Mic: true, Window: true, Input: true, MCP: true}}
	}
	if g := a.current.Load(); g.validAt(time.Now()) {
		return g
	}
	return &grantSet{}
}
func (a *accessControl) sends(p Provider, pixels bool) bool {
	if a == nil {
		return true
	}
	g := a.read()
	return g.Text && (!pixels || g.Pixels) && p == g.destination && !a.paused.Load()
}
func (s *service) authorize(op string, r request) error {
	if s.access == nil {
		return nil
	}
	g := s.access.read()
	switch op {
	case "windows", "stream", "frame":
		if !g.Window || !s.safeScreen() {
			return needAccess
		}
	case "grant", "connect":
		if !s.safeScreen() || !g.MCP || !g.Window || (r.Actions && !g.Input) {
			return needAccess
		}
	case "voice", "handsfree", "assistant", "speech-settings":
		if (op == "voice" || r.Enabled || op == "speech-settings" && r.Goal == "meter") && !g.Mic {
			return needAccess
		}
	case "watch":
		if !g.Window || !s.access.sends(r.Provider, true) {
			return needAccess
		}
	case "testProvider":
		if !s.access.sends(r.Provider, false) {
			return needAccess
		}
	}
	return nil
}
func (s *service) grantAccess(r request) error {
	if s.access == nil || s.locked.Load() || s.detached.Load() || s.expired(time.Now()) {
		return needAccess
	}
	var p permissions
	if r.Access != nil {
		p = *r.Access
	}
	if p.Pixels && (!p.Text || !p.Window) || p.MCP && !p.Window {
		return errors.New("Choose local window access for MCP or images, and text for model images.")
	}
	dest := Provider{}
	if p.Text {
		dest = r.Provider
		if dest.Vendor == "" || dest.Vendor == "offline" || checkProvider(dest) != nil {
			return errors.New("Save a valid model in Settings before granting sharing.")
		}
	}
	if !validMask(p.Mask) {
		return errors.New("Use left, top, right, bottom percentages from 0 to 100.")
	}
	if len(p.Private) > 512 || (p.Window || len(p.Displays) > 0) && !s.access.safe(p) {
		return errors.New("Access paused. Close protected or private windows before resuming.")
	}
	if err := s.validateScope(p); err != nil {
		return err
	}
	// Retire old work before publishing a replacement. No provider secrets
	// are returned in the public grant summary or written to preferences.
	s.access.current.Store(nil)
	s.stopLocked(false)
	s.access.paused.Store(false)
	s.access.current.Store(&grantSet{permissions: p, destination: dest, until: time.Now().Add(30 * time.Minute)})
	return nil
}
func (s *service) guardEffects(f effects) effects {
	return effects{
		windows: func() ([]Window, error) {
			if !s.access.read().Window || !s.safeScreen() {
				return nil, needAccess
			}
			g := s.access.current.Load()
			wins, err := f.windows()
			if g == nil || s.access.read() != g || !s.safeScreen() {
				return nil, needAccess
			}
			return wins, err
		},
		capture: func(ctx context.Context, id string) ([]byte, error) {
			g := s.access.read()
			if !g.Window || !s.safeScreen() {
				return nil, needAccess
			}
			data, err := f.capture(context.WithValue(ctx, maskKey{}, g.Mask), id)
			if ctx.Err() != nil || s.access.read() != g || !s.safeScreen() {
				return nil, needAccess
			}
			return data, err
		},
		plan: func(ctx context.Context, p Provider, q string, b []byte, h []Action) (Action, error) {
			if unsafePrompt(q, h) || !s.access.sends(p, len(b) > 0) || ctx.Err() != nil || !s.safeScreen() {
				return Action{}, needAccess
			}
			g := s.access.current.Load()
			if g == nil || !s.access.sends(p, len(b) > 0) {
				return Action{}, needAccess
			}
			result, err := f.plan(ctx, p, q, b, h)
			if ctx.Err() != nil || s.access.read() != g || !s.safeScreen() {
				return Action{}, needAccess
			}
			return result, err
		},
		act: func(ctx context.Context, id, mode string, a Action) error {
			if !s.access.read().Input || ctx.Err() != nil || !s.safeScreen() {
				return needAccess
			}
			return f.act(ctx, id, mode, a)
		},
	}
}
func (s *service) permittedInput(ctx context.Context, a Action, f voiceFocus) error {
	if !s.access.read().Input || s.access != nil && !s.safeScreen() {
		return needAccess
	}
	return voiceAction(ctx, a, f)
}

func (s *service) scope() map[string]any {
	return map[string]any{"displays": monitors(), "access": s.access.read().permissions, "paused": s.access != nil && !s.safeScreen()}
}

// Use the same gate for new acquisitions and buffered reads. Mark the
// generation unavailable synchronously, then cancel workers outside their locks.
var inspectPrivacy func(permissions) bool

func (a *accessControl) safe(p permissions) bool { return a.check == nil || a.check(p) }
func (s *service) safeScreen() bool {
	a := s.access
	if a == nil {
		return true
	}
	g := a.read()
	if a.paused.Load() {
		return false
	}
	if !g.Window && len(g.Displays) == 0 && !g.Input {
		return true
	}
	var layoutErr error
	if len(g.Displays) > 0 {
		_, layoutErr = selected(g.Displays, monitors())
	}
	if layoutErr == nil && a.safe(g.permissions) {
		return a.current.Load() == g && !a.paused.Load()
	}
	if a.current.CompareAndSwap(g, nil) {
		a.paused.Store(true)
		go func() {
			s.startMu.Lock()
			defer s.startMu.Unlock()
			if a.current.Load() == nil && a.paused.Load() {
				s.stopLocked(true)
			}
		}()
	}
	return false
}
func (s *service) watchPrivacy() {
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			g := s.access.read()
			if g.Window || len(g.Displays) > 0 {
				s.safeScreen()
			}
		}
	}
}
