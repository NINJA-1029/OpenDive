package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestVoiceCapabilityHelp(t *testing.T) {
	if len(commandCapabilities) == 0 {
		t.Fatal("empty capability list")
	}
	for _, c := range commandCapabilities {
		if c.Example == "" || c.Targets == "" || c.Input == "" || c.Risk == "" || c.Cancel == "" {
			t.Errorf("incomplete command definition: %+v", c)
		}
	}
	for _, c := range commandCapabilities {
		a, ok := localCommand(c.Example)
		if !ok || a.Kind != c.kind || !strings.Contains(consoleCapabilityHelp(), c.Example) {
			t.Errorf("missing console capability %q", c.Example)
		}
		if _, allowed := voiceCapability(a); allowed != c.Voice {
			t.Errorf("wrong voice policy for %q", c.Example)
		}
	}
	for _, goal := range []string{"help", "what can you do"} {
		f := setupFixture()
		res := f.must(t, request{Goal: goal, Mode: "drive", Provider: Provider{Vendor: "local"}}, "done")
		if len(f.actions) != 0 || f.sent != 0 || f.captures != 0 || f.pending != nil || res.Detail != consoleCapabilityHelp() {
			t.Errorf("help should answer locally with no target or provider: %+v", res)
		}
		v := conversation{}
		got := v.respond(t.Context(), goal, "", voiceFocus{})
		if got == "" || got != voiceCapabilityHelp() {
			t.Errorf("voice help diverged for %q: %q", goal, got)
		}
	}
}

func TestVoiceNavigationMatchesConsole(t *testing.T) {
	for phrase, key := range map[string]string{"go to top": "ctrl+home", "go to bottom": "ctrl+end", "start of line": "home", "end of line": "end"} {
		t.Run(phrase, func(t *testing.T) {
			local, ok := localCommand(phrase)
			if !ok || local.Kind != "press" || local.Key != key || validate(local, false) != nil {
				t.Fatalf("console navigation failed: %+v", local)
			}
			spoken, _, known := voiceIntent("OpenDive " + phrase)
			if !known || spoken.Kind != local.Kind || spoken.Key != key {
				t.Fatalf("voice navigation failed: %+v", spoken)
			}
		})
	}
	for _, a := range []Action{{Kind: "press", Key: "enter"}, {Kind: "press", Key: "ctrl+s"}, {Kind: "press", Key: "alt+f4"}, {Kind: "click", X: 1, Y: 1}, {Kind: "open", Text: "https://example.invalid"}, {Kind: "shell"}, {Kind: "media", Key: "arbitrary"}} {
		msg, ok := voiceCapability(a)
		if ok || !strings.Contains(strings.ToLower(msg), "console") {
			t.Errorf("missing console handoff for %+v: %q", a, msg)
		}
	}
}

func TestVoiceSequenceStopsAtBoundary(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"success", "pagedown,pageup,pagedown"},
		{"cancelled before", ""},
		{"cancelled midway", "pagedown"},
		{"focus change", "pagedown"},
		{"failed", "pagedown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := voiceFocus{window: 1, thread: 2, control: 3, pid: 4, processBorn: 5}
			current := initial
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "cancelled before" {
				cancel()
			}
			var steps []string
			v := conversation{focus: func() voiceFocus { return current },
				act: func(ctx context.Context, a Action, f voiceFocus) error {
					if f != initial || ctx.Err() != nil || a.Kind != "press" {
						t.Fatal("invalid target, action or context")
					}
					steps = append(steps, a.Key)
					switch tc.name {
					case "cancelled midway":
						cancel()
					case "focus change":
						current.control++
					case "failed":
						return errors.New("mock input failure")
					}
					return nil
				},
				answer: func(context.Context, string, string) (string, error) {
					t.Fatal("local sequence reached provider")
					return "", nil
				},
			}
			v.respond(ctx, "OpenDive page down then page up and then page down", "", initial)
			if got := strings.Join(steps, ","); got != tc.want {
				t.Fatalf("ran %q, expected %q", got, tc.want)
			}
		})
	}
}

func TestVoiceRejectsWholeUnsafeSequence(t *testing.T) {
	focus := voiceFocus{window: 1, thread: 2, control: 3, pid: 4, processBorn: 5}
	v := conversation{focus: func() voiceFocus { return focus },
		act: func(context.Context, Action, voiceFocus) error {
			t.Fatal("executed part of unsafe sequence")
			return nil
		},
		answer: func(context.Context, string, string) (string, error) {
			t.Fatal("unsafe sequence reached provider")
			return "", nil
		},
	}
	if reply := v.respond(t.Context(), "open calculator then page down", "", focus); !strings.Contains(strings.ToLower(reply), "console") {
		t.Error("expected handoff for input after launch")
	}
	for _, tail := range []string{"press enter", "click center", "press alt+f4", "open https://example.invalid", "send email", "type my password", "page up then page down then page up"} {
		reply := v.respond(t.Context(), "OpenDive page down then "+tail, "", focus)
		if reply != privacyReply && !strings.Contains(strings.ToLower(reply), "console") {
			t.Errorf("%q: missing review explanation: %q", tail, reply)
		}
	}
}

func TestVoiceLiteralThen(t *testing.T) {
	steps, _, ok := voicePlan("OpenDive type hello then open calculator")
	if !ok || len(steps) != 1 || steps[0].Kind != "type" || steps[0].Text != "hello then open calculator" {
		t.Fatalf("dictation split into commands: %+v", steps)
	}
	if question := modelQuestion("OpenDive page down then page up"); question != "" {
		t.Error("local sequence retained as a model question")
	}
}
