package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type islandMessage struct {
	Key, Op, Goal, Ticket, ID, Title, View                                       string
	Epoch                                                                        uint64
	Seq                                                                          int
	Width, Height, Radius                                                        int
	Follow, Remember, Session, Qwen, Pixels, Mic, Input, Window, Vision, Reduced bool
}

func decodeIsland(raw, key string) (islandMessage, bool) {
	var m islandMessage
	if len(raw) > 32000 || json.Unmarshal([]byte(raw), &m) != nil || key == "" || m.Key != key || len(m.Goal) > 6000 || m.Seq < 0 {
		return m, false
	}
	return m, true
}

// This snapshot does not consume review tickets or dashboard notifications.
func (s *service) islandSnapshot() map[string]any {
	g := s.access.read()
	v := s.assistant.status()
	s.activity.mu.Lock()
	running := s.activity.running != ""
	s.activity.mu.Unlock()
	s.app.mu.Lock()
	busy := s.app.busy
	s.app.mu.Unlock()
	s.audio.mu.Lock()
	mic := s.audio.listening
	s.audio.mu.Unlock()
	watch := s.watch.status()
	return map[string]any{
		"follow": g.follow, "remembered": g.remembered, "session": g.session, "askSession": s.askSession, "setup": s.setup.snapshot(), "epoch": s.stopEpoch.Load(), "voice": v, "peak": s.assistant.takePeak(),
		"mic": mic || v.Active || s.hands.running(), "stream": s.stream.Status(),
		"watch": watch.Active, "watchResult": watch.Result, "watchError": watch.Error,
		"busy": busy, "running": running,
		"draining": busy || s.audio.workers.pending() != nil || s.watchWorkers.pending() != nil || s.islandWorkers.pending() != nil || v.Phase == "Stopping" || len(s.stream.gate()) != 0,
		"window":   g.Window, "input": g.Input, "allowMic": g.Mic,
		"qwen": g.Text && g.destination == localQwen(), "whisper": bundledWhisper == "yes",
		"provider": g.destination.Vendor, "vision": g.Text && g.Pixels && g.Window,
		"paused": s.access.paused.Load(), "locked": s.locked.Load(),
	}
}

func (s *service) islandCall(ctx context.Context, m islandMessage) (any, error) {
	if m.Op == "stop" {
		if err := waitForVoiceStop(ctx, s.stop(true), s.audio.workers.pending(), s.watchWorkers.pending(), s.islandWorkers.pending()); err != nil {
			return nil, err
		}
		// Cancellation invalidates a ticket immediately. Wait for the actual
		// worker and any in-flight native frame before acknowledging completion.
		for {
			s.app.mu.Lock()
			busy := s.app.busy
			s.app.mu.Unlock()
			if !busy && len(s.stream.gate()) == 0 {
				return nil, nil
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if s.locked.Load() || ctx.Err() != nil || m.Epoch != s.stopEpoch.Load() {
		return nil, errors.New("session changed")
	}
	if q, ok := parseRead(m.Goal); ok && (m.Op == "start" || m.Op == "ask") {
		return s.readFromIsland(ctx, m, q)
	}
	switch m.Op {
	case "pauseSetup":
		s.setup.pause()
		return nil, nil
	case "retrySetup":
		if !s.setup.snapshot().Retry {
			return nil, errors.New("Setup is not paused.")
		}
		s.setup.start(s.ctx, true)
		return nil, nil
	case "checkQwen":
		return nil, checkOllama(ctx, localSpeechClient)
	case "ask":
		return s.askQwen(ctx, m)
	case "history":
		return s.activity.list(""), nil
	case "windows":
		return s.raw.windows()
	case "start", "advance", "steer", "switch":
		r := request{Mode: "drive", Goal: m.Goal, Ticket: m.Ticket, ID: m.ID}
		if m.Op == "start" && m.Vision {
			g := s.access.read()
			if !g.Window || !g.Pixels || !g.Text || !s.safeScreen() {
				return nil, needAccess
			}
			r.Provider = g.destination
			if m.ID == "primary" && g.session && g.destination == localQwen() {
				return s.askQwen(ctx, m)
			}
		}
		out, _, err := s.reviewStep(ctx, m.Op, r, "", &m.Epoch)
		if err != nil {
			return nil, err
		}
		if out.Phase == "share" && out.Ticket != "" && s.access.sends(localQwen(), true) && s.safeScreen() {
			out, _, err = s.reviewStep(ctx, "advance", request{Mode: "drive", Ticket: out.Ticket}, "", &m.Epoch)
			if err != nil {
				return nil, err
			}
		}
		if m.Epoch != s.stopEpoch.Load() || out.Image != "" && (!s.access.read().Window || !s.safeScreen()) {
			return nil, needAccess
		}
		return out, nil
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.locked.Load() || ctx.Err() != nil || m.Epoch != s.stopEpoch.Load() || s.ctx.Err() != nil {
		return nil, errors.New("session changed")
	}
	switch m.Op {
	case "access":
		// Only the fixed loopback model can be enabled from the island.
		if m.Pixels && (!m.Window || !m.Qwen) {
			return nil, needAccess
		}
		var dest Provider
		if m.Qwen {
			dest = localQwen()
		}
		p := permissions{follow: m.Session && m.Follow && m.Window && m.Input, Mic: m.Mic, Window: m.Window, Input: m.Input, Text: m.Qwen, Pixels: m.Pixels}
		old := s.access.read()
		p.Private, p.Mask = old.Private, old.Mask
		if (p.Window || p.Input) && !s.access.safe(p) {
			return nil, errors.New("close protected windows first")
		}
		if err := s.validateScope(p); err != nil {
			return nil, err
		}
		enabled := p.Mic || p.Window || p.Input || p.Text
		remember := enabled && m.Remember && m.Session && s.resident.Load()
		var saveErr error
		if m.Remember || old.remembered || m.Session {
			saveErr = saveIslandAccess(p, remember)
			if saveErr != nil && enabled {
				return nil, saveErr
			}
		}
		s.access.current.Store(nil)
		s.stopLocked(true)
		s.access.paused.Store(false)
		if enabled {
			g := &grantSet{remembered: remember, permissions: p, destination: dest, session: m.Session && s.resident.Load()}
			if !g.session {
				g.until = time.Now().Add(30 * time.Minute)
			}
			s.access.current.Store(g)
		}
		return nil, saveErr
	case "mic":
		if s.access.paused.Load() {
			return nil, needAccess
		}
		p := localQwen()
		return nil, s.startVoice(request{LongPause: true, Mode: s.barMode, RequireWake: s.barWake, Cloud: s.access.sends(p, false), Provider: p}, true)
	case "observe":
		if err := s.authorize("stream", request{}); err != nil {
			return nil, err
		}
		if s.assistant.status().Active || s.stream.Status().Active || m.ID == "" || m.Title == "" {
			return nil, errors.New("select a window and stop other capture first")
		}
		defer s.wakeMonitor()
		return nil, s.stream.startSelected(s.ctx, s.raw, m.ID, m.Title, 2)
	case "watch":
		g := s.access.read()
		r := request{ID: m.ID, Goal: m.Goal, Mode: "preview", Provider: g.destination}
		if !s.safeScreen() || m.ID == "" || r.Provider.Vendor != m.Title {
			return nil, needAccess
		}
		if err := s.authorize("watch", r); err != nil {
			return nil, err
		}
		return nil, s.startWatch(r)
	case "unwatch":
		s.watch.stop()
		return nil, nil
	}
	return nil, errors.New("unsupported island operation")
}
