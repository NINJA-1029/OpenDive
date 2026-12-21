package main

import (
	"strings"
	"time"
)

// A native launch has no browser heartbeat. Keep the service alive without
// treating the absent console as a connected controller.
func (s *service) launchSurface(windows bool, args []string) error {
	if !windows || len(args) == 1 && args[0] == "--console" {
		return s.openConsole()
	}
	s.resident.Store(true)
	s.pinned.Store(true)
	s.startMu.Lock()
	s.barPause = true
	s.startMu.Unlock()
	return nil
}

// Called only after a local choice on the bar. Existing grants keep their
// original expiry and destination. This cannot add screen or network access.
func (s *service) allowLocal(mic, input bool, epoch uint64) bool {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.access == nil || s.locked.Load() || s.access.paused.Load() || s.ctx.Err() != nil || s.stopEpoch.Load() != epoch {
		return false
	}
	prev := s.access.current.Load()
	next := grantSet{until: time.Now().Add(30 * time.Minute)}
	if prev != nil {
		if !time.Now().Before(prev.until) {
			return false
		}
		next = *prev
	}
	next.Mic = next.Mic || mic
	next.Input = next.Input || input
	return s.access.current.CompareAndSwap(prev, &next)
}

func overlayHint(v voiceStatus, summary string, sharing, paused bool) string {
	if paused {
		return "Access paused · Ctrl+Alt+O"
	}
	if sharing {
		return "Screen sharing active · Esc to stop"
	}
	if v.Active && v.Phase == "Starting" {
		return "Starting microphone…"
	}
	if v.Active && v.Phase == "Hearing" {
		return "Hearing you…"
	}
	if v.Active && v.Phase == "Thinking" {
		return "Working…"
	}
	if strings.Contains(summary, "language pack") {
		return "Install English desktop speech"
	}
	if strings.Contains(summary, "selected input unavailable") {
		return "Right-click mic · choose input"
	}
	if strings.Contains(summary, "connect a model") {
		return "Offline · try “open calculator”"
	}
	if summary != "" {
		return strings.Join(strings.Fields(summary), " ")
	}
	if !v.Active {
		return "Type a command…"
	}
	if v.Vendor != "" && v.Vendor != "offline" {
		return "Listening · " + islandDestination(v.Vendor)
	}
	return "Listening… Try “open calculator”"
}

func needsActionGrant(text string) bool {
	steps, _, ok := voicePlan(barCommand(text))
	return ok && len(steps) > 0
}

func compactBounds(work [4]int32, dpi, x, y int32, center bool) (int32, int32, int32, int32) {
	if dpi <= 0 {
		dpi = 96
	}
	aw, ah := work[2]-work[0], work[3]-work[1]
	if aw <= 0 || ah <= 0 {
		return 0, 0, 0, 0
	}
	w := min(348*dpi/96, aw, ah*348/48)
	h := w * 48 / 348
	if center {
		x = work[0] + (aw-w)/2
		y = work[1] + 12*dpi/96
	}
	return max(work[0], min(x, work[2]-w)), max(work[1], min(y, work[3]-h)), w, h
}
