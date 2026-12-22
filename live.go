package main

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"
)

type watchInfo struct {
	Active bool   `json:"active"`
	Goal   string `json:"goal"`
	Result string `json:"result"`
	Error  string `json:"error"`
	Count  int    `json:"count"`
}
type watcher struct {
	mu         sync.Mutex
	stopFn     context.CancelFunc
	generation uint64
	info       watchInfo
}

func (w *watcher) status() watchInfo { w.mu.Lock(); defer w.mu.Unlock(); return w.info }
func (w *watcher) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopFn != nil {
		w.stopFn()
	}
	w.stopFn = nil
	w.generation++
	w.info = watchInfo{}
}
func withPreferences(goal, instructions string) string {
	if strings.TrimSpace(instructions) != "" {
		return goal + "\nUser preferences for this task: " + instructions
	}
	return goal
}
func (s *service) startWatch(r request) error {
	if r.Mode != "guide" && r.Mode != "preview" {
		return errors.New("choose guidance or observation")
	}
	if strings.TrimSpace(r.Goal) == "" || len(r.Goal) > 6000 || len(r.Instructions) > 4800 {
		return errors.New("enter a short monitoring goal")
	}
	if err := checkProvider(r.Provider); err != nil {
		return err
	}
	w := &s.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	stream := s.stream.Status()
	if !stream.Active || (r.ID != "" && r.ID != stream.ID) {
		return errors.New("start streaming the selected window first")
	}
	if w.stopFn != nil {
		w.stopFn()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	w.stopFn = cancel
	w.generation++
	w.info = watchInfo{Active: true, Goal: r.Goal}
	finish := s.watchWorkers.begin()
	go func(gen uint64) { defer finish(); s.monitorFrames(ctx, gen, stream.ID, r, 5*time.Second, 60) }(w.generation)
	return nil
}

// This loop can suggest or draw, never dispatch input. Only the newest changed
// frame is considered. Slow inference cannot create a queue of stale images.
func (s *service) monitorFrames(ctx context.Context, gen uint64, id string, r request, interval time.Duration, limit int) {
	w := &s.watch
	var seq uint64
	var last watchSample
	var grant *grantSet
	if s.access != nil {
		grant = s.access.read()
	}
	var fail error
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.generation != gen {
			return
		}
		w.info.Active = false
		if fail != nil {
			w.info.Error = fail.Error()
		}
		if w.stopFn != nil {
			w.stopFn()
			w.stopFn = nil
		}
	}()
	if q, ok := parseRead(r.Goal); ok && q.Kind == "watch" {
		o, err := s.awaitExport(ctx, id)
		w.mu.Lock()
		if w.generation == gen && ctx.Err() == nil {
			if err != nil {
				fail = err
			} else {
				w.info.Result = o.answer()
			}
		}
		w.mu.Unlock()
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	prefix := "Watch this window. Give a short observation or answer with kind done. Never perform input. "
	if r.Mode == "guide" {
		prefix = "Show the next control with a single move action, or explain the next step with kind done. Never perform input. "
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		info, img := s.stream.Latest(seq)
		if !info.Active || info.ID != id {
			fail = errors.New("selected stream ended")
			return
		}
		if len(img) == 0 || time.Now().UnixMilli()-info.Captured > 5500 {
			timer.Reset(min(interval, 350*time.Millisecond))
			continue
		}
		seq = info.Seq
		if s.access != nil && s.access.read() != grant {
			fail = needAccess
			return
		}
		sample := sampleWatch(img)
		if last.equivalent(sample) {
			timer.Reset(interval)
			continue
		}
		last = sample
		w.mu.Lock()
		if gen != w.generation || ctx.Err() != nil {
			w.mu.Unlock()
			return
		}
		w.info.Count++
		count := w.info.Count
		w.mu.Unlock()
		call, cancel := context.WithTimeout(ctx, 90*time.Second)
		a, err := s.app.fx.plan(call, r.Provider, prefix+withPreferences(r.Goal, r.Instructions), img, nil)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = validate(a, true)
		}
		if err != nil {
			fail = err
			return
		}
		cur, latest := s.stream.Latest(seq)
		if !cur.Active || cur.ID != id {
			return
		}
		result := describe(a)
		if len(latest) > 0 && (!last.equivalent(sampleWatch(latest)) || r.Mode == "guide" && changed(img, latest)) {
			result = "The window changed. Checking a newer image."
		} else if r.Mode == "guide" {
			switch a.Kind {
			case "point", "arrow", "highlight", "circle":
				if err := s.app.fx.act(ctx, id, "guide", a); err != nil {
					fail = err
					return
				}
			case "click", "move", "right", "double", "drag":
				if err := s.app.fx.act(ctx, id, "guide", Action{Kind: "move", X: a.X, Y: a.Y}); err != nil {
					fail = err
					return
				}
			}
		}
		w.mu.Lock()
		if gen != w.generation {
			w.mu.Unlock()
			return
		}
		w.info.Result = result
		w.mu.Unlock()
		if count >= limit {
			fail = errors.New("monitoring limit reached. Start again to continue")
			return
		}
		timer.Reset(interval)
	}
}

type ear struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	gen    int
}

func (h *ear) running() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.cancel != nil }
func (h *ear) stop() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	active := h.cancel != nil
	if active {
		h.cancel()
		h.cancel = nil
	}
	h.gen++
	return active
}
func (s *service) handsFree(enable bool) {
	h := &s.hands
	h.stop()
	if !enable {
		return
	}
	s.audio.halt()
	h.mu.Lock()
	ctx, cancel := context.WithCancel(s.ctx)
	h.cancel = cancel
	gen := h.gen
	h.mu.Unlock()
	finish := s.audio.workers.begin()
	go func() {
		defer finish()
		defer cancel()
		err := continuousSpeech(ctx, func(phrase string) {
			text, ok := wakeCommand(phrase)
			if !ok || ctx.Err() != nil {
				return
			}
			if strings.EqualFold(strings.TrimRight(text, ".!?"), "stop") {
				s.stop(true)
				return
			}
			a := &s.audio
			a.mu.Lock()
			defer a.mu.Unlock()
			if ctx.Err() == nil && a.cancel == nil {
				a.transcript = text
			}
		})
		h.mu.Lock()
		defer h.mu.Unlock()
		if gen != h.gen {
			return
		}
		h.cancel = nil
		if err != nil && ctx.Err() == nil {
			s.audio.mu.Lock()
			s.audio.problem = err.Error()
			s.audio.mu.Unlock()
		}
	}()
}
func (s *service) endStream() {
	s.stream.Stop()
	s.watch.stop()
	s.disconnect()
}
func (s *service) frame(after uint64) any {
	info, img := s.stream.Latest(after)
	out := map[string]any{"stream": info}
	if img != nil {
		out["image"] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(img)
	}
	return out
}
