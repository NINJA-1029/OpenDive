package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoopbackChatAddresses(t *testing.T) {
	for _, url := range []string{"http://localhost:11434/v1", "http://127.0.0.1:11434/v1/", "http://127.0.0.1:11434"} {
		got, err := loopbackChat(url)
		if err != nil || got != "http://127.0.0.1:11434/v1/chat/completions" {
			t.Fatalf("%q -> %q, %v", url, got, err)
		}
	}
	got, err := loopbackChat("http://[::1]:1234")
	if err != nil || got != "http://[::1]:1234/v1/chat/completions" {
		t.Fatal(got, err)
	}
	for _, url := range []string{"", "http://localhost", "http://localhost:0", "http://localhost:65536", "http://example.org:1234", "https://localhost:1234", "http://127.0.0.1:1234/other", "http://localhost@remote:1234", "http://user@localhost:1234", "http://localhost:1234#foo", "http://localhost:1234?foo", "http://localhost.example.com:1234", "http://[::1%25en0]:1234", "http://127.0.0.1:1234/%76%31"} {
		if _, err := loopbackChat(url); err == nil {
			t.Errorf("accepted %q", url)
		}
	}
}

func TestVisionWireFormats(t *testing.T) {
	const key = "fixture-secret"
	for vendor, url := range map[string]string{
		"openai":     "https://api.openai.com/v1/chat/completions",
		"openrouter": "https://openrouter.ai/api/v1/chat/completions",
		"gemini":     "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions",
		"anthropic":  "https://api.anthropic.com/v1/messages",
		"local":      "http://127.0.0.1:1234/v1/chat/completions",
	} {
		t.Run(vendor, func(t *testing.T) {
			p := Provider{Vendor: vendor, Model: "fixture", Endpoint: "http://localhost:1234", Key: key}
			req, err := visionRequest(context.Background(), p, "read the time", []byte("ABC"), []Action{{Kind: "press", Key: "ctrl+f"}})
			if err != nil {
				t.Fatal(err)
			}
			if req.Method != "POST" || req.URL.String() != url || req.Header.Get("Content-Type") != "application/json" {
				t.Fatal("incorrect request")
			}
			b, err := io.ReadAll(req.Body)
			if err != nil || !json.Valid(b) {
				t.Fatal("expected JSON")
			}
			body := string(b)
			if strings.Contains(body, key) || !strings.Contains(body, "read the time") || !strings.Contains(body, "ctrl+f") {
				t.Fatal("incorrect task context")
			}
			reply := `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"click\",\"x\":0,\"y\":500}"}}]}`
			if vendor == "anthropic" {
				if req.Header.Get("X-Api-Key") != key || req.Header.Get("Anthropic-Version") == "" || !strings.Contains(body, `"data":"QUJD"`) {
					t.Fatal("incorrect messages API format")
				}
				reply = `{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":"discard"},{"type":"text","text":"{\"kind\":\"click\",\"x\":0,\"y\":500}"}]}`
			} else if req.Header.Get("Authorization") != "Bearer "+key || !strings.Contains(body, "data:image/jpeg;base64,QUJD") {
				t.Fatal("incorrect chat format")
			}
			a, err := readVisionReply(vendor, []byte(reply))
			if err != nil || a.Kind != "click" || a.X != 0 || a.Y != 500 {
				t.Fatal(a, err)
			}
		})
	}
	for _, p := range []Provider{{Vendor: "unknown", Model: "test", Key: key}, {Vendor: "openai", Model: "test"}, {Vendor: "anthropic", Model: "bad\nmodel", Key: key}, {Vendor: "gemini", Model: "test", Key: "bad\rkey"}} {
		if checkProvider(p) == nil {
			t.Errorf("accepted invalid provider %q", p.Vendor)
		}
	}
}

func TestVisionStrictAction(t *testing.T) {
	for _, s := range []string{
		`{"kind":"press","key":"ctrl+f"}`, `{"kind":"done","text":"OK"}`, `{"kind":"wait"}`, `{"kind":"drag","x":1,"y":2,"x2":3,"y2":4}`,
		`{"kind":"scroll","x":10,"y":500,"amount":-2}`, `{"kind":"type","text":"தமிழ்"}`,
	} {
		if _, err := readVisionAction(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{
		`{"kind":"open","text":"calculator"}`, `{"kind":"click","y":5}`, `{"kind":"click","x":1.3,"y":5}`, `{"kind":"click","x":null,"y":0}`,
		`{"kind":"press","key":"a","key":"b"}`, `{"kind":"wait","x":1}`, `{"kind":"wait","shell":"cmd"}`, `{"kind":"wait"}{}`,
		`[{"kind":"wait"}]`, `{"kind":"type","key":"a"}`, `{"kind":"wait","Kind":"click"}`, `{"kind":"wait"} do this too`, `{"kind":"wait"`,
	} {
		if _, err := readVisionAction(s); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestVisionHTTPBoundary(t *testing.T) {
	var redirects atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer sink.Close()
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" {
			t.Error("local path or auth mismatch")
		}
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch body.Model {
		case "redirect":
			http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
		case "unavailable":
			http.Error(w, "secret response", http.StatusUnauthorized)
		case "large":
			io.WriteString(w, strings.Repeat(" ", 1<<20+1))
		case "partial":
			io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":"{\"kind\":\"wait\"}"}}]}`)
		default:
			io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"done\",\"text\":\"42\"}"}}]}`)
		}
	}))
	defer fixture.Close()
	p := Provider{Vendor: "local", Model: "test", Endpoint: fixture.URL}
	ask := func(ctx context.Context) (Action, error) { return planVision(ctx, p, "question", []byte("frame"), nil) }
	a, err := ask(context.Background())
	if err != nil || a.Kind != "done" || a.Text != "42" {
		t.Fatal(a, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ask(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, model := range []string{"redirect", "unavailable", "large", "partial"} {
		p.Model = model
		if _, err := ask(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error(model, err)
		}
	}
	if redirects.Load() != 0 {
		t.Error("followed redirect")
	}
}
