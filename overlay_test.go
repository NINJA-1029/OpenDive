package main

import (
	"strings"
	"testing"
	"time"
)

func TestOverlayStartupAndRelaunch(t *testing.T) {
	for _, args := range [][]string{nil, {"--tray"}} {
		s := trayFixture(t)
		s.detached.Store(true)
		s.access = &accessControl{}
		s.launchUI = func(string) error { t.Fatal("unexpected console"); return nil }
		if s.launchSurface(true, args) != nil || !s.pinned.Load() || !s.resident.Load() || s.expireController(time.Now().Add(time.Hour)) {
			t.Fatal("bar needs a browser")
		}
		s.trayAction("show")
		if !s.revealBar.Load() || s.assistant.status().Active || s.access.current.Load() != nil {
			t.Fatal("relaunch changed access")
		}
	}
	s := trayFixture(t)
	count := 0
	s.launchUI = func(string) error { count++; return nil }
	if s.launchSurface(true, []string{"--console"}) != nil || count != 1 {
		t.Fatal("explicit advanced mode failed")
	}
}
func TestLocalOverlayConsent(t *testing.T) {
	s := trayFixture(t)
	s.detached.Store(true)
	s.resident.Store(true)
	s.access = &accessControl{}
	if !s.allowLocal(true, false, 0) {
		t.Fatal("mic")
	}
	g := s.access.read()
	if !g.Mic || g.Input || g.Text || g.Pixels || g.MCP || g.Window || len(g.Displays) > 0 {
		t.Fatal("unexpected scope")
	}
	if !s.allowLocal(false, true, 0) || !s.access.read().Input || s.access.read().until != g.until {
		t.Fatal("changed expiry")
	}
	s.trayAction("lock")
	if s.allowLocal(true, true, 0) || s.access.read().Mic {
		t.Fatal("locked")
	}
	s.trayAction("unlock")
	if s.allowLocal(true, true, 0) {
		t.Fatal("stale menu")
	}
	for _, q := range []string{"what time is it", "help", ""} {
		if needsActionGrant(q) {
			t.Fatal(q)
		}
	}
	for _, q := range []string{"open calculator", "type hello", "scroll down"} {
		if !needsActionGrant(q) {
			t.Fatal(q)
		}
	}
}
func TestCompactBarBounds(t *testing.T) {
	for _, r := range [][4]int32{{-1920, 0, 0, 1080}, {0, 0, 1920, 1040}, {-250, 30, 0, 180}} {
		for _, dpi := range []int32{96, 144, 192} {
			x, y, w, h := compactBounds(r, dpi, r[2]-3, r[3]-2, false)
			if x < r[0] || y < r[1] || x+w > r[2] || y+h > r[3] || w <= 0 || h <= 0 {
				t.Fatal(r, dpi)
			}
		}
	}
	if msg := overlayHint(voiceStatus{}, "", false, false); msg != "Ask OpenDive…" {
		t.Fatal(msg)
	}
	if msg := overlayHint(voiceStatus{Active: true, Phase: "Listening"}, "", false, false); !strings.Contains(msg, "Listening") {
		t.Fatal(msg)
	}
}
func TestMicSilentHintAndLocalCommand(t *testing.T) {
	result := make(chan string, 8)
	done := make(chan string, 1)
	v := conversation{ctx: t.Context(), events: make(chan voiceEvent, 16), replyMode: "captions", publish: func(_, text string) {
		if text != "" {
			result <- text
		}
	}}
	go func() { done <- v.loop() }()
	for _, k := range []string{"ready", "silent"} {
		v.send(voiceEvent{kind: k})
	}
	if !strings.Contains(awaitVoice(t, result), "No sound") {
		t.Fatal("silent device")
	}
	v.send(voiceEvent{kind: "final", text: "what time is it"})
	if !strings.Contains(awaitVoice(t, result), "It's") {
		t.Fatal("wake-free command")
	}
	v.send(voiceEvent{kind: "final", text: "stop listening"})
	awaitVoice(t, done)
}

func TestMeterListeningAndPrivacy(t *testing.T) {
	v := voiceStatus{Active: true, Phase: "Listening", Vendor: "offline"}
	if !showMeter(v, "", false, false) || showMeter(v, "No sound", false, false) || showMeter(v, "", true, false) || showMeter(v, "", false, true) {
		t.Fatal("meter obscures feedback")
	}
	v.Vendor = "openai"
	if showMeter(v, "", false, false) {
		t.Fatal("hidden provider")
	}
	var m waveMeter
	now := time.Now()
	m.advance(now, 0)
	if m.pixel(245, 10, 248, 38) != 0 {
		t.Fatal("false sound")
	}
	m.advance(now.Add(64*time.Millisecond), 100)
	if m.pixel(245, 10, 248, 38) == 0 {
		t.Fatal("peak missing")
	}
	m.advance(now.Add(time.Second), 0)
	if m.bars != [42]uint8{} {
		t.Fatal("stale samples")
	}
	if micPixel(0, 0, 1, true) == 0 || micPixel(0, 0, 1, false) != 0 {
		t.Fatal("stop and mic states")
	}
}
