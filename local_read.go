package main

import (
	"context"
	"errors"
	"strings"
)

type readQuery struct{ Kind, Label string }
type readSource struct {
	Window
	Handle uintptr
	X, Y   int
}
type observation struct {
	State  string
	Bounds [4]int
	Method string
}

var noReading = errors.New("No verified local reading. Keep the target visible and try again.")
var readSourceNow = func(string) (readSource, error) { return readSource{}, noReading }
var inspectControls = func(context.Context, readSource, readQuery) (observation, error) { return observation{}, noReading }

func parseRead(raw string) (readQuery, bool) {
	if q, ok := wakeCommand(raw); ok {
		raw = q
	}
	text := normalizedSpeech(raw)
	switch text {
	case "tell me when the export finishes", "tell me when export finishes", "tell me when the export is done", "watch export", "watch the export":
		return readQuery{Kind: "watch"}, true
	case "export status", "check export status", "is the export finished", "has the export finished", "is the export done":
		return readQuery{Kind: "export"}, true
	}
	if strings.HasPrefix(text, "find label ") {
		return readQuery{"label", strings.TrimPrefix(text, "find label ")}, true
	}
	for _, suffix := range []string{" button enabled", " button disabled", " button available"} {
		if strings.HasPrefix(text, "is ") && strings.HasSuffix(text, suffix) {
			return readQuery{"button", strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSuffix(text, suffix), "is "), "the "))}, true
		}
	}
	return readQuery{}, false
}

func (o observation) answer() string {
	switch o.State {
	case "enabled":
		return "The button is enabled."
	case "disabled":
		return "The button is disabled."
	case "visible":
		return "The label is visible."
	case "complete":
		return "Export finished."
	case "failed":
		return "Export failed."
	case "working":
		return "Export in progress."
	}
	return noReading.Error()
}

func (s *service) readLocal(ctx context.Context, id string, q readQuery) (observation, error) {
	if q.Kind == "watch" && s.access != nil {
		return s.awaitExport(ctx, id)
	}
	if s.access == nil || len(q.Label) > 80 || q.Kind != "export" && (q.Label == "" || privateText(q.Label) || unsafePrompt(q.Label, nil)) {
		return observation{}, needAccess
	}
	g := s.access.read()
	if id == "primary" {
		id = ""
	}
	epoch := s.stopEpoch.Load()
	valid := func() bool {
		return ctx.Err() == nil && s.ctx.Err() == nil && epoch == s.stopEpoch.Load() && !s.locked.Load() && g.Window && s.access.read() == g && s.safeScreen()
	}
	if !valid() || id == "" && !g.session {
		return observation{}, needAccess
	}
	src, err := readSourceNow(id)
	if err != nil || src.ID == "" || id != "" && src.ID != id {
		return observation{}, noReading
	}
	current := func() bool {
		if !valid() {
			return false
		}
		now, err := readSourceNow(id)
		return err == nil && now == src
	}
	k := readKey{g, src, q, epoch}
	out, err := s.reads.run(ctx, k, func() (observation, error) { return resolveRead(ctx, k, current) })
	if !current() {
		return observation{}, needAccess
	}
	if err != nil || out.State == "" {
		return observation{}, noReading
	}
	return out, nil
}

func (s *service) readFromIsland(parent context.Context, m islandMessage, q readQuery) (any, error) {
	s.startMu.Lock()
	if m.Epoch != s.stopEpoch.Load() || s.locked.Load() || s.assistant.status().Active {
		s.startMu.Unlock()
		return nil, needAccess
	}
	ctx, cancel := context.WithCancel(parent)
	if s.barCancel != nil {
		s.barCancel()
	}
	s.barCancel = cancel
	finish := s.islandWorkers.begin()
	s.startMu.Unlock()
	defer finish()
	defer cancel()
	o, err := s.readLocal(ctx, m.ID, q)
	if err != nil {
		return nil, err
	}
	return reply{Phase: "done", Label: o.answer(), Detail: "Local window check"}, nil
}
