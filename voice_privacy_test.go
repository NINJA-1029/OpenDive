package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestVoiceProviderPrivacy(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"done\",\"text\":\"Wednesday\"}"}}]}`)
	}))
	defer server.Close()
	p := Provider{Vendor: "local", Model: "test", Endpoint: server.URL, Key: "gardenTeapot"}
	for _, pair := range []struct{ question, previous string }{
		{"mi contraseña es melocotón", ""},
		{"continue", "கடவுச்சொல்"},
		{"word is peach", "my pass"},
		{"three four", "one two"},
		{"what does ١٢٣٤٥٦ mean", ""},
		{"continue", "１２３４"},
		{"continue", p.Key},
		{"what is 2026-02-30", ""},
		{"what is 1234", ""},
	} {
		if _, err := voiceAnswer(t.Context(), p, pair.question, pair.previous); err == nil {
			t.Errorf("accepted protected speech %+v", pair)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("blocked speech caused %d HTTP requests", n)
	}
	reply, err := voiceAnswer(t.Context(), p, "What day was April 1, 2026?", "2026-04-01")
	if err != nil || reply != "Wednesday" || requests.Load() != 1 {
		t.Fatalf("ordinary date question returned %q, %v, requests=%d", reply, err, requests.Load())
	}
}

func TestVoiceDropsPrivateTurns(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fragments   []string
		interrupted bool
	}{
		{"uncued beginning", []string{"pass", "OpenDive word is meadow"}, false},
		{"uncued ending", []string{"OpenDive tell me about my API", "key is meadow"}, false},
		{"split typing", []string{"OpenDive type my pass", "word is meadow"}, false},
		{"split keyword", []string{"OpenDive my pass", "OpenDive word is peach"}, false},
		{"split digits", []string{"OpenDive one two", "OpenDive three four"}, false},
		{"typing", []string{"OpenDive type mi contraseña"}, false},
		{"typing provider key", []string{"OpenDive type gardenTeapot"}, false},
		{"interrupted question", []string{"OpenDive word is peach"}, true},
		{"protected reply", []string{"OpenDive describe the sky"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idle := make(chan string, 2)
			thinking := make(chan struct{}, 1)
			v := conversation{
				ctx: t.Context(), events: make(chan voiceEvent, 8), settle: 20 * time.Millisecond,
				providerKey: "gardenTeapot",
				act: func(context.Context, Action, voiceFocus) error {
					t.Error("protected speech reached desktop input")
					return nil
				},
				answer: func(ctx context.Context, q, prior string) (string, error) {
					if prior != "" {
						t.Errorf("retained protected turn %q", prior)
					}
					switch q {
					case "my pass":
						if !tc.interrupted {
							t.Error("first fragment reached model before correction")
							return "", nil
						}
						thinking <- struct{}{}
						<-ctx.Done()
						return "", ctx.Err()
					case "describe the sky":
						return "mi contraseña es melocotón", nil
					case "describe the sea":
						return "Blue", nil
					default:
						t.Errorf("protected speech reached model %q", q)
						return "", nil
					}
				},
				say: func(_ context.Context, text string) error {
					if text != privacyReply && text != "Blue" {
						t.Errorf("unexpected playback %q", text)
					}
					return nil
				},
				publish: func(phase, text string) {
					if text != "" && text != privacyReply && text != "Blue" {
						t.Errorf("unexpected status %q", text)
					}
					if phase == "Listening" {
						idle <- text
					}
				},
			}
			done := make(chan string, 1)
			go func() { done <- v.loop() }()
			if tc.interrupted {
				v.send(voiceEvent{kind: "final", text: "OpenDive my pass"})
				awaitVoice(t, thinking)
			}
			for _, fragment := range tc.fragments {
				v.send(voiceEvent{kind: "final", text: fragment})
			}
			if got := awaitVoice(t, idle); got != privacyReply {
				t.Errorf("expected privacy reply, got %q", got)
			}
			v.send(voiceEvent{kind: "final", text: "OpenDive describe the sea"})
			if got := awaitVoice(t, idle); got != "Blue" {
				t.Errorf("unexpected follow-up reply %q", got)
			}
			v.send(voiceEvent{kind: "final", text: "stop listening"})
			awaitVoice(t, done)
		})
	}
}
