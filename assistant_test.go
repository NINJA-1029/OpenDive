package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVoiceBoundary(t *testing.T) {
	v := conversation{
		act: func(context.Context, Action, voiceFocus) error {
			t.Fatal("blocked request reached desktop")
			return nil
		},
		answer: func(context.Context, string, string) (string, error) {
			t.Fatal("blocked request reached model")
			return "", nil
		},
	}
	for _, phrase := range []string{"type my password", "pin one two three four", "open https://example.com", "call 1 2 3 4", "send my notes", "read my clipboard", "a@b.com", "my API key is xyz", "show bank balance", "delete all messages"} {
		if v.respond(t.Context(), phrase, "", voiceFocus{}) != privacyReply {
			t.Errorf("failed to filter %q", phrase)
		}
	}
	for _, phrase := range []string{"press enter", "click 1 1", "cut", "paste", "press alt+f4", "open settings", "close tab"} {
		if !strings.Contains(v.respond(t.Context(), phrase, "", voiceFocus{}), "console") {
			t.Error(phrase)
		}
	}
	for phrase, kind := range map[string]string{"OpenDive please open calculator.": "open", "open a new tab": "press", "start notepad": "open", "scroll down two": "scroll", "next tab": "press", "turn down the volume": "media", "type Good morning!": "type"} {
		a, _, ok := voiceIntent(phrase)
		if !ok || a.Kind != kind {
			t.Error(phrase, a)
		}
	}
}
func TestVoiceTextOnly(t *testing.T) {
	for _, vendor := range []string{"responses", "openai", "local", "anthropic", "gemini", "openrouter"} {
		p := Provider{Vendor: vendor, Model: "test", Endpoint: "http://127.0.0.1:9000/v1"}
		req, err := modelRequest(t.Context(), p, conversationRules, []byte("hello"), nil)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(req.Body)
		if strings.Contains(string(data), "image") || !strings.Contains(string(data), "hello") {
			t.Fatal(vendor, string(data))
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "ice cream") || !strings.Contains(string(body), "what flavor") {
			t.Error("context missing")
		}
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"click\",\"x\":50,\"y\":100}"}}]}`)
	}))
	defer srv.Close()
	_, err := voiceAnswer(t.Context(), Provider{Vendor: "local", Model: "test", Endpoint: srv.URL}, "what flavor", "ice cream")
	if err == nil {
		t.Fatal("accepted executable model output")
	}
}

func awaitVoice[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case x := <-c:
		return x
	case <-time.After(3 * time.Second):
		t.Fatal("voice event timed out")
		var z T
		return z
	}
}
func TestVoiceBargeIn(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type call struct {
		q, prior string
		ctx      context.Context
	}
	answers := make(chan call, 8)
	playback := make(chan call, 8)
	finished := make(chan string, 1)
	v := conversation{ctx: ctx, events: make(chan voiceEvent, 32), settle: 15 * time.Millisecond, publish: func(string, string) {}}
	v.answer = func(ctx context.Context, q, prior string) (string, error) {
		answers <- call{q, prior, ctx}
		if q == "describe the sky" {
			<-ctx.Done()
			return "stale", nil
		}
		return "Blue with clouds", nil
	}
	v.say = func(ctx context.Context, text string) error {
		playback <- call{text, "", ctx}
		<-ctx.Done()
		return ctx.Err()
	}
	go func() { finished <- v.loop() }()
	emit := func(kind, text string) { v.send(voiceEvent{kind: kind, text: text}) }
	emit("final", "OpenDive describe the sky")
	first := awaitVoice(t, answers)
	if first.q != "describe the sky" {
		t.Fatal(first.q)
	}
	emit("start", "")
	awaitVoice(t, first.ctx.Done())
	emit("final", "OpenDive at noon")
	second := awaitVoice(t, answers)
	if second.prior != first.q || second.q != "at noon" {
		t.Fatal(second)
	}
	spoken := awaitVoice(t, playback)
	if spoken.q != "Blue with clouds" {
		t.Fatal(spoken.q)
	}
	emit("partial", "blue with")
	emit("partial", "and at night")
	awaitVoice(t, spoken.ctx.Done())
	emit("final", "OpenDive and at night")
	third := awaitVoice(t, answers)
	if !strings.Contains(third.prior, "at noon") || !strings.Contains(third.prior, "Blue with clouds") {
		t.Fatal(third)
	}
	emit("final", "stop listening")
	if err := awaitVoice(t, finished); err != "" {
		t.Fatal(err)
	}
}
func TestVoiceCancellationBeforeDispatch(t *testing.T) {
	acts := make(chan Action, 4)
	v := conversation{ctx: t.Context(), events: make(chan voiceEvent, 8), settle: 20 * time.Millisecond, publish: func(string, string) {},
		act: func(_ context.Context, a Action, _ voiceFocus) error { acts <- a; return nil }, say: func(context.Context, string) error { return nil }}
	done := make(chan string, 1)
	go func() { done <- v.loop() }()
	for _, text := range []string{"open calculator", "cancel", "open paint"} {
		v.send(voiceEvent{kind: "final", text: text})
	}
	if a := awaitVoice(t, acts); a.Text != "paint" {
		t.Fatal(a)
	}
	v.send(voiceEvent{kind: "final", text: "stop listening"})
	awaitVoice(t, done)
}

func TestOnlyAddressedSpeechReachesModel(t *testing.T) {
	calls := make(chan string, 8)
	idle := make(chan bool, 4)
	v := conversation{ctx: t.Context(), events: make(chan voiceEvent, 16), settle: 10 * time.Millisecond,
		publish: func(phase, _ string) {
			if phase == "Listening" {
				idle <- true
			}
		}, say: func(context.Context, string) error { return nil },
		answer: func(_ context.Context, q, prior string) (string, error) {
			calls <- q + "|" + prior
			return "Blue", nil
		},
		act: func(context.Context, Action, voiceFocus) error { t.Fatal("unexpected input"); return nil },
	}
	for _, phrase := range []string{"someone nearby", "type hello", "OpenDive my api_key is abc", "OpenDive recovery phrase", "OpenDive my pass.word"} {
		v.respond(t.Context(), phrase, "", voiceFocus{})
	}
	done := make(chan string, 1)
	go func() { done <- v.loop() }()
	for _, phrase := range []string{"OpenDive describe the sky", "nearby conversation"} {
		v.send(voiceEvent{kind: "final", text: phrase})
	}
	awaitVoice(t, idle)
	v.send(voiceEvent{kind: "final", text: "OpenDive what is blue"})
	if call := awaitVoice(t, calls); call != "what is blue|" {
		t.Fatal(call)
	}
	v.send(voiceEvent{kind: "final", text: "stop listening"})
	awaitVoice(t, done)
}

func TestVoiceTargetAtSpeechStart(t *testing.T) {
	initial := voiceFocus{10, 20, 30, 40, 50}
	for _, next := range []voiceFocus{{11, 20, 30, 40, 50}, {10, 21, 30, 40, 50}, {10, 20, 31, 40, 50}, {10, 20, 30, 41, 50}, {10, 20, 30, 40, 51}, {10, 20, 30, 40, 0}, {}} {
		if initial.matches(next) || (voiceFocus{}).matches(voiceFocus{}) {
			t.Fatal("accepted changed or missing focus")
		}
	}
	got := make(chan voiceFocus, 1)
	v := conversation{ctx: t.Context(), events: make(chan voiceEvent, 8), settle: time.Millisecond,
		publish: func(string, string) {}, say: func(context.Context, string) error { return nil },
		focus: func() voiceFocus { return initial },
		act:   func(_ context.Context, _ Action, f voiceFocus) error { got <- f; return nil },
	}
	done := make(chan string, 1)
	go func() { done <- v.loop() }()
	v.send(voiceEvent{kind: "start"})
	v.send(voiceEvent{kind: "partial", text: "type"})
	v.send(voiceEvent{kind: "final", text: "OpenDive type hello"})
	if !initial.matches(awaitVoice(t, got)) {
		t.Fatal("target rebound after speech began")
	}
	v.send(voiceEvent{kind: "final", text: "stop listening"})
	awaitVoice(t, done)
}

func TestPauseKeepsContextAndForgetClearsIt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	prior := make(chan string, 4)
	playing := make(chan context.Context, 4)
	v := conversation{ctx: ctx, events: make(chan voiceEvent, 16), settle: time.Millisecond,
		publish: func(string, string) {},
		answer:  func(_ context.Context, _, previous string) (string, error) { prior <- previous; return "Blue", nil },
		say:     func(ctx context.Context, _ string) error { playing <- ctx; <-ctx.Done(); return ctx.Err() },
	}
	done := make(chan string, 1)
	go func() { done <- v.loop() }()
	emit := func(text string) { v.send(voiceEvent{kind: "final", text: text}) }
	emit("OpenDive describe the sky")
	if awaitVoice(t, prior) != "" {
		t.Fatal("unexpected context")
	}
	first := awaitVoice(t, playing)
	emit("stop talking")
	awaitVoice(t, first.Done())
	emit("OpenDive make it shorter")
	if previous := awaitVoice(t, prior); !strings.Contains(previous, "describe the sky") || !strings.Contains(previous, "Blue") {
		t.Fatal(previous)
	}
	second := awaitVoice(t, playing)
	emit("forget that")
	awaitVoice(t, second.Done())
	emit("OpenDive what about sunsets")
	if awaitVoice(t, prior) != "" {
		t.Fatal("forgotten context persisted")
	}
	emit("stop listening")
	awaitVoice(t, done)
}

func TestVoiceInputRequiresContinuousTarget(t *testing.T) {
	editor := voiceFocus{10, 20, 30, 40, 50}
	field := editor
	field.control++
	other := voiceFocus{11, 21, 31, 41, 51}
	const typeText = "OpenDive type hello"
	type sample struct {
		kind, text string
		target     voiceFocus
	}
	for _, tc := range []struct {
		name     string
		events   []sample
		dispatch voiceFocus
		want     string
	}{
		{"missing start", []sample{{"partial", "type", editor}, {"final", typeText, editor}}, editor, ""},
		{"rejected start", []sample{{"start", "", editor}, {"empty", "", editor}, {"final", typeText, editor}}, editor, ""},
		{"lost editor", []sample{{"start", "", editor}, {"final", typeText, other}}, other, ""},
		{"switched back", []sample{{"start", "", editor}, {"partial", "type", field}, {"final", typeText, editor}}, editor, ""},
		{"changed during pause", []sample{{"start", "", editor}, {"final", "scroll down", editor}}, other, ""},
		{"correction in other field", []sample{{"start", "", editor}, {"final", "OpenDive type hi", editor}, {"start", "", field}, {"final", typeText, field}}, field, ""},
		{"launch", []sample{{"start", "", editor}, {"final", "open calculator", other}}, other, "open"},
		{"volume", []sample{{"final", "volume up", voiceFocus{}}}, voiceFocus{}, "media"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var front voiceFocus
			calls := make(chan string, 1)
			replies := make(chan string, 1)
			v := conversation{ctx: ctx, events: make(chan voiceEvent, 8), settle: time.Millisecond,
				focus:   func() voiceFocus { return front },
				publish: func(string, string) {},
				say:     func(_ context.Context, text string) error { replies <- text; return nil },
				act:     func(_ context.Context, a Action, _ voiceFocus) error { calls <- a.Kind; return nil },
			}
			// Queue everything before starting the consumer. Sampling only on
			// dequeue would silently redirect every action to tc.dispatch.
			for _, e := range tc.events {
				front = e.target
				v.send(voiceEvent{kind: e.kind, text: e.text})
			}
			front = tc.dispatch
			done := make(chan string, 1)
			go func() { done <- v.loop() }()
			reply := awaitVoice(t, replies)
			cancel()
			awaitVoice(t, done)
			close(calls)
			if kind := <-calls; kind != tc.want || (kind == "" && !strings.Contains(reply, "focus")) {
				t.Fatalf("action %q, reply %q", kind, reply)
			}
		})
	}
}
