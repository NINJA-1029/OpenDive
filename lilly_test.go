package main

import "testing"

func TestLillyVoiceRouting(t *testing.T) {
	for _, cue := range []string{"Lilly", "Lily", "LILLY", "OpenDive", "open dive"} {
		raw := " " + cue + ", open Calculator."
		steps, _, ok := voicePlan(raw)
		if !ok || len(steps) != 1 || steps[0].Kind != "open" || modelQuestion(raw) != "" {
			t.Errorf("local command misrouted: %q", raw)
		}
		if q := modelQuestion(cue + ", explain gravity"); q != "explain gravity" {
			t.Errorf("unexpected model question: %q", q)
		}
		if q := modelQuestion(cue + " my password is secret"); q != "" {
			t.Error("private question reached model")
		}
		if screenIntent(cue+" stop sharing") != "stop" {
			t.Error("missing screen control")
		}
	}
	for _, raw := range []string{"Lilly", "Lilly!", "Lillypad click", "tell Lilly to click", "Lilyane type Hello"} {
		if _, ok := wakeCommand(raw); ok || modelQuestion(raw) != "" {
			t.Errorf("unexpected wake: %q", raw)
		}
	}
	if text, ok := wakeCommand("Lilly, type Hello Lilly!"); !ok || text != "type Hello Lilly!" {
		t.Error("changed dictated text")
	}
}

func TestLillyWhisperTranscript(t *testing.T) {
	r := parseWhisper([]byte(`{"transcription":[{"text":" Lily, open calculator.","tokens":[{"id":3,"p":0.9}]}]}`))
	a, _, ok := voiceIntent(r.text)
	if r.kind != "final" || !ok || a.Kind != "open" {
		t.Fatal(r, a)
	}
}

func TestWhisperLongPauseAcrossUtterances(t *testing.T) {
	g := speechGate{longPause: true}
	block := make([]byte, 1600)
	for range 2 {
		for range 6 {
			g.push(block, 1000)
		}
		for i := 1; i <= 20; i++ {
			kind, _ := g.push(block, 0)
			if (i < 20 && kind != "") || (i == 20 && kind != "decode") {
				t.Fatalf("unexpected event at %d: %q", i, kind)
			}
		}
	}
}
