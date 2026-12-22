package main

import (
	"context"
	"strings"
	"testing"
)

func TestDisplayChoice(t *testing.T) {
	ds := []display{{ID: "left", X: -1920, W: 1920, H: 1080}, {ID: "top", Y: -900, W: 1600, H: 900}, {ID: "main", W: 1920, H: 1080}}
	for _, tc := range []struct {
		x, y int
		want string
	}{{-460, 10, "left"}, {-20, 20, "main"}, {14, -620, "top"}, {4000, 500, ""}} {
		d, ok := displayForRect(ds, tc.x, tc.y, 500, 400)
		if d.ID != tc.want || ok != (tc.want != "") {
			t.Fatal(d, ok)
		}
	}
}

func TestSpokenPilotCorrection(t *testing.T) {
	s, _ := desktopFixture(t)
	g := s.access.read()
	g.Mic = true
	open, place := openExample, placeExample
	t.Cleanup(func() { openExample = open; placeExample = place })
	starts, moves := 0, 0
	openExample = func(context.Context, func() bool) (demoPair, error) {
		starts++
		return demoPair{browser: "b", note: "n"}, nil
	}
	placeExample = func(_ context.Context, p demoPair, allowed func() bool) (demoPair, error) {
		if !allowed() || p.browser != "b" || p.note != "n" || p.swapped != (moves == 1) {
			t.Fatal("target or ordering changed")
		}
		moves++
		return p, nil
	}
	f := voiceFocus{1, 2, 3, 4, 5}
	v := conversation{desktop: s.spokenDesktop, focus: func() voiceFocus { return f }}
	run := func(text string) string { return v.respond(t.Context(), "OpenDive, desktop task "+text, "", f) }
	run("run the browser and Notepad demo")
	if starts != 0 {
		t.Fatal("existing grant widened")
	}
	g.follow = true
	if x := run("run the browser and Notepad demo"); !strings.HasPrefix(x, "Opened") {
		t.Fatal(x)
	}
	if x := run("swap the demo windows"); !strings.HasPrefix(x, "Swapped") {
		t.Fatal(x)
	}
	next := *g
	s.access.current.Store(&next)
	run("swap the demo windows")
	if starts != 1 || moves != 2 {
		t.Fatal(starts, moves)
	}
	if _, ok := desktopPhrase("desktop task open calculator"); ok {
		t.Fatal("missing wake phrase")
	}
}
