package main

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	"image/jpeg"
	"testing"
	"time"
)

func TestSessionScopes(t *testing.T) {
	s := trayFixture(t)
	s.access = &accessControl{}
	if s.authorize("windows", request{}) == nil || s.authorize("voice", request{}) == nil {
		t.Fatal("implicit grant")
	}
	p := Provider{Vendor: "openai", Model: "test", Key: "fake"}
	g := &grantSet{permissions: permissions{Mic: true, Text: true}, destination: p, until: time.Now().Add(time.Minute)}
	s.access.current.Store(g)
	if !s.access.sends(p, false) || s.access.sends(p, true) {
		t.Fatal("scope mismatch")
	}
	p.Model = "different"
	if s.access.sends(p, false) {
		t.Fatal("provider changed")
	}
	if err := s.grantAccess(request{}); err != nil || s.access.read().Mic {
		t.Fatal("revoke", err)
	}
	g.until = time.Now().Add(-time.Second)
	s.access.current.Store(g)
	if s.access.read().Mic {
		t.Fatal("expired")
	}
}
func TestWithdrawDuringCapture(t *testing.T) {
	s := trayFixture(t)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{permissions: permissions{Window: true}, until: time.Now().Add(time.Minute)})
	f := s.guardEffects(effects{capture: func(context.Context, string) ([]byte, error) {
		s.access.current.Store(nil)
		return []byte("stale"), nil
	}})
	if b, err := f.capture(t.Context(), "id"); err == nil || len(b) > 0 {
		t.Fatal("stale frame")
	}
}

func TestExcludedDisplayAndHotPlug(t *testing.T) {
	s := trayFixture(t)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{permissions: permissions{Displays: []string{"left"}}, until: time.Now().Add(time.Minute)})
	old, grab := monitors, sampleDesktop
	defer func() { monitors, sampleDesktop = old, grab }()
	ds := []display{{ID: "left", X: -1920, W: 1920, H: 1080}, {ID: "secret", W: 1080, H: 1920}}
	monitors = func() []display { return ds }
	n := 0
	sampleDesktop = func(_ context.Context, _ *service, d display) (grid, error) {
		if d.ID != "left" {
			t.Fatal("excluded display reached capture")
		}
		n++
		var a grid
		for i := range a {
			a[i] = byte(80 * n)
		}
		return a, nil
	}
	if _, err := s.snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	ds = append(ds, display{ID: "new"})
	if msg, err := s.snapshot(t.Context()); err != nil || msg != "About 100 percent of display 1 changed." {
		t.Fatal(msg, err)
	}
	ds = ds[1:]
	if _, err := s.snapshot(t.Context()); err != layoutChanged || n != 2 {
		t.Fatal("stale monitor")
	}
}

func TestExplicitScreenQuestions(t *testing.T) {
	calls := 0
	v := conversation{screen: func(ctx context.Context, intent string) string { calls++; return "local" },
		answer: func(context.Context, string, string) (string, error) { return "ordinary", nil }}
	for _, q := range []string{"hello", "OpenDive explain colors", "what changed on my screen"} {
		v.respond(t.Context(), q, "", voiceFocus{})
	}
	if calls != 0 {
		t.Fatal("implicit capture")
	}
	for range 2 {
		q := "OpenDive, what changed on my screen?"
		if modelQuestion(q) != "" || v.respond(t.Context(), q, "", voiceFocus{}) != "local" {
			t.Fatal("screen request routed externally")
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	s := trayFixture(t)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{permissions: permissions{Mic: true, Window: true, Displays: []string{"test"}}, until: time.Now().Add(time.Minute)})
	s.localScreen(t.Context(), "stop")
	g := s.access.read()
	if !g.Mic || g.Window || len(g.Displays) > 0 {
		t.Fatal("screen stop exceeded scope")
	}
}

func TestSensitiveTransitionBlocksDelivery(t *testing.T) {
	s := trayFixture(t)
	unsafe := false
	s.access = &accessControl{check: func(permissions) bool { return !unsafe }}
	s.access.current.Store(&grantSet{permissions: permissions{Window: true, Input: true, Text: true, Pixels: true, MCP: true}, until: time.Now().Add(time.Minute)})
	sends := 0
	f := s.guardEffects(effects{
		capture: func(context.Context, string) ([]byte, error) { unsafe = true; return []byte("canary"), nil },
		plan: func(context.Context, Provider, string, []byte, []Action) (Action, error) {
			sends++
			return Action{}, nil
		},
		act: func(context.Context, string, string, Action) error { sends++; return nil },
	})
	if b, err := f.capture(t.Context(), "a"); err == nil || b != nil {
		t.Fatal("returned unsafe image")
	}
	unsafe = false
	_, _ = f.plan(t.Context(), Provider{}, "", []byte("canary"), nil)
	_ = f.act(t.Context(), "a", "drive", Action{})
	if sends != 0 || !s.access.paused.Load() || s.access.read().MCP {
		t.Fatal("automatic resume")
	}
}

func TestSpokenComparisonThroughPrivacyFilter(t *testing.T) {
	done := make(chan string, 1)
	spoken := make(chan string, 2)
	v := conversation{ctx: t.Context(), events: make(chan voiceEvent, 4), publish: func(string, string) {},
		screen: func(context.Context, string) string { return "local change" },
		say:    func(_ context.Context, text string) error { spoken <- text; return nil }}
	go func() { done <- v.loop() }()
	v.send(voiceEvent{kind: "final", text: "OpenDive, what changed on my screen?"})
	if got := awaitVoice(t, spoken); got != "local change" {
		t.Fatal(got)
	}
	v.send(voiceEvent{kind: "final", text: "stop listening"})
	awaitVoice(t, done)
}

func TestSanitizedEgress(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	if err := maskRegions(img, []int{10, 50, 30, 75}, [][4]int{{220, 100, 60, 22}}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	decoded, err := jpeg.Decode(&b)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []image.Point{{245, 110}, {120, 250}, {550, 120}, {300, 10}, {300, 390}} {
		r, g, b, _ := decoded.At(p.X, p.Y).RGBA()
		if max(r, g, b) > 0x4000 {
			t.Fatalf("unmasked area at %v", p)
		}
	}
	if r, _, _, _ := decoded.At(350, 200).RGBA(); r < 0xe000 {
		t.Fatal("overmasked control")
	}
	if maskRegions(img, nil, [][4]int{{-5, 10, 60, 40}}) == nil || validMask([]int{40, 30, 10, 90}) {
		t.Fatal("invalid region accepted")
	}
	s := trayFixture(t)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{permissions: permissions{Window: true, Text: true, Pixels: true}, until: time.Now().Add(time.Minute)})
	receiver := s.guardEffects(effects{plan: func(context.Context, Provider, string, []byte, []Action) (Action, error) {
		t.Fatal("canary left machine")
		return Action{}, nil
	}})
	for _, q := range []string{"password synthetic-canary", "पासवर्ड परीक्षण", "123٤٥٦", "密码 synthetic", "user@example.test"} {
		if _, err := receiver.plan(t.Context(), Provider{}, q, []byte{1}, nil); err == nil {
			t.Fatal("allowed private text")
		}
	}
	if _, err := receiver.plan(t.Context(), Provider{}, "next", []byte{1}, []Action{{Text: "secret canary"}}); err == nil {
		t.Fatal("allowed history")
	}
}
