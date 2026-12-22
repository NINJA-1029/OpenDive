package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

type display struct {
	ID              string
	X, Y, W, H, DPI int
}

var layoutChanged = errors.New("Display layout changed. Review Access and select displays again.")
var monitors = func() []display { return nil }
var sampleDesktop = func(context.Context, *service, display) (grid, error) { return grid{}, needAccess }

const cols, rows = 48, 30

type grid [cols * rows]byte
type workspace struct {
	mu       sync.Mutex
	owner    *grantSet
	previous []grid
}

func selected(ids []string, available []display) ([]display, error) {
	var result []display
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return nil, layoutChanged
		}
		j := slices.IndexFunc(available, func(d display) bool { return d.ID == id })
		if j < 0 {
			return nil, layoutChanged
		}
		result = append(result, available[j])
	}
	return result, nil
}
func (s *service) validateScope(p permissions) error {
	if len(p.Displays) > 0 {
		_, err := selected(p.Displays, monitors())
		return err
	}
	return nil
}

// Display samples are deliberately not Window IDs or stream frames.
// No downstream planner, provider or MCP client can request their bytes.
func (s *service) snapshot(ctx context.Context) (string, error) {
	if s.access == nil {
		return "", needAccess
	}
	g := s.access.read()
	if len(g.Displays) == 0 {
		return "", needAccess
	}
	w := &s.access.workspace
	w.mu.Lock()
	defer w.mu.Unlock()
	before := monitors()
	targets, err := selected(g.Displays, before)
	if err != nil {
		return "", err
	}
	current := make([]grid, len(targets))
	for i, d := range targets {
		if ctx.Err() != nil || s.access.read() != g || !s.safeScreen() {
			return "", needAccess
		}
		current[i], err = sampleDesktop(ctx, s, d)
		if err != nil {
			return "", err
		}
	}
	if !slices.Equal(before, monitors()) {
		return "", layoutChanged
	}
	if ctx.Err() != nil || s.access.read() != g || !s.safeScreen() {
		return "", needAccess
	}
	answer := fmt.Sprintf("Local snapshot of %d display(s). Ask again to compare.", len(targets))
	if w.owner == g && len(w.previous) == len(current) {
		answer = "No major visual changes."
		for i, frame := range current {
			changes, total := 0, 0
			for j, x := range frame {
				y := w.previous[i][j]
				if x == 0 || y == 0 {
					continue
				}
				total++
				if int(x)-int(y) > 24 || int(y)-int(x) > 24 {
					changes++
				}
			}
			if total > 0 && changes*100 >= total {
				answer = fmt.Sprintf("About %d percent of display %d changed.", changes*100/total, i+1)
				break
			}
		}
	}
	w.owner, w.previous = g, current
	return answer, nil
}

func maskedCell(x, y int, m []int) bool {
	return y < 3 || y >= rows-3 || x >= cols-10 || len(m) == 4 && x*100 < m[2]*cols && (x+1)*100 > m[0]*cols && y*100 < m[3]*rows && (y+1)*100 > m[1]*rows
}

func screenIntent(q string) string {
	text, ok := wakeCommand(q)
	if !ok {
		return ""
	}
	if _, yes := parseRead(text); yes {
		return "local:" + text
	}
	switch normalizedSpeech(text) {
	case "what changed on my screen", "what changed on the screen", "what changed on my desktop", "compare my screen", "take a screen snapshot", "what s on my screen", "what is on my screen":
		return "compare"
	case "stop sharing", "stop screen sharing", "stop viewing my screen":
		return "stop"
	}
	return ""
}
func (s *service) localScreen(ctx context.Context, intent string) string {
	if ctx.Err() != nil {
		return ""
	}
	if text, ok := strings.CutPrefix(intent, "local:"); ok {
		q, _ := parseRead(text)
		o, err := s.readLocal(ctx, "", q)
		if err != nil {
			return noReading.Error()
		}
		return o.answer()
	}
	if intent == "stop" {
		s.startMu.Lock()
		defer s.startMu.Unlock()
		if ctx.Err() != nil {
			return ""
		}
		if s.access != nil {
			if g := s.access.current.Load(); g != nil {
				next := *g
				next.Window, next.MCP, next.Pixels = false, false, false
				next.Displays = nil
				s.access.current.Store(&next)
			}
			s.access.workspace.clear()
		}
		s.endStream()
		s.dismiss(false)
		return "Screen access stopped."
	}
	text, err := s.snapshot(ctx)
	if ctx.Err() != nil {
		return ""
	}
	if err != nil {
		return "Screen unavailable. Choose displays in Access, or cancel."
	}
	return text
}

func (w *workspace) clear() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.owner, w.previous = nil, nil
}
