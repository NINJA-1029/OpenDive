package main

import "testing"

func TestRoutineLocalReviewBoundary(t *testing.T) {
	for _, goal := range []string{"scroll down", "move 100 100", "open calculator", "open notepad", "open paint", "open explorer", "open settings", "open clock", "open desktop", "open pictures", "open documents", "open downloads", "open task manager"} {
		f := setupFixture()
		f.must(t, request{ID: "editor", Mode: "drive", Goal: goal}, "done")
		if len(f.actions) != 1 {
			t.Fatalf("%s: actions %v", goal, f.actions)
		}

	}
	for _, goal := range []string{"type hello", "click 10 10", "press enter", "open https://example.com"} {
		f := setupFixture()
		f.must(t, request{ID: "editor", Mode: "drive", Goal: goal}, "approve")
		if len(f.actions) != 0 {
			t.Fatalf("%s bypassed review", goal)
		}
	}
}

func TestModelRoutineStillReviewed(t *testing.T) {
	f := setupFixture()
	f.next = Action{Kind: "scroll", Amount: -1}
	s := f.must(t, visual(), "share")
	f.must(t, request{Ticket: s.Ticket}, "approve")
	if len(f.actions) != 0 {
		t.Fatal("model action bypassed review")
	}

}
