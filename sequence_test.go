package main

import (
	"context"
	"testing"
)

func TestSequenceStopsAtUnexpectedWindow(t *testing.T) {
	s, f := desktopFixture(t)
	s.access.read().follow = true
	old := activeDisplay
	defer func() { activeDisplay = old }()
	activeDisplay = func() (desktopState, error) {
		if len(f.actions) > 0 {
			return desktopState{focus: "popup"}, nil
		}
		return desktopState{focus: "editor"}, nil
	}
	_, err := s.runDesktop(context.Background(), islandMessage{Goal: "page down then zoom in"})
	if err == nil || len(f.actions) != 1 || f.sent != 0 {
		t.Fatal(err, f.actions)
	}
}
func TestSequencePolicy(t *testing.T) {
	for _, q := range []string{"page down then press enter", "page up then delete all", "type hi then open calculator"} {
		if a, _ := localSteps(q); len(a) != 0 {
			t.Fatal(a)
		}
	}
	for _, a := range []Action{{Kind: "press", Key: "enter"}, {Kind: "type", Text: "approve"}, {Kind: "click"}} {
		if _, err := plannerStep("read the page", a); err == nil {
			t.Fatal(a)
		}
	}
	if a, e := localSteps("open notepad and then type Hello"); e != nil || len(a) != 2 {
		t.Fatal(a, e)
	}
}
