package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Both voice and vision must stop at a rejected response. Never follow a
// redirect with user data, retry a chargeable request, or display diagnostics.
func TestProviderFailures(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308, 400, 401, 403, 404, 408, 409, 413, 415, 422, 429, 500, 502, 503, 504} {
		for _, mode := range []string{"voice", "vision"} {
			t.Run(fmt.Sprintf("%s/HTTP%d", mode, code), func(t *testing.T) {
				var hits atomic.Int32
				marker := secret()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if hits.Add(1) != 1 {
						w.WriteHeader(500)
						return
					}
					w.Header().Set("Location", "/other")
					w.Header().Set("Retry-After", "1")
					http.Error(w, marker, code)
				}))
				defer srv.Close()
				p := Provider{Vendor: "local", Model: "test", Endpoint: srv.URL, Key: secret()}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				var err error
				if mode == "voice" {
					var text string
					text, err = voiceAnswer(ctx, p, "describe snow", "")
					if text != "" {
						t.Error("untrusted reply returned")
					}
				} else {
					var action Action
					action, err = planVision(ctx, p, "describe snow", []byte("frame"), nil)
					if action.Kind != "" {
						t.Error("received action on failure")
					}
				}
				if err == nil || strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), p.Key) || hits.Load() != 1 || ctx.Err() != nil {
					t.Fatalf("expected one rejected request with safe diagnostics, got %d requests", hits.Load())
				}
			})
		}
	}
}

func TestConsoleSessionBoundary(t *testing.T) {
	s := service{ctx: t.Context(), host: "127.0.0.1:9999", token: secret()}
	handler := s.handler()
	for _, route := range []string{"status", "assistant", "voice", "stream", "connect", "advance", "quit"} {
		for _, change := range []string{"origin", "host", "missing-token", "wrong-token", "method", "extra-field", "trailing-object"} {
			t.Run(route+"/"+change, func(t *testing.T) {
				body := "{}"
				code := http.StatusForbidden
				switch change {
				case "extra-field":
					body = `{"unexpected":true}`
					code = 400
				case "trailing-object":
					body = "{}{}"
					code = 400
				}
				req := httptest.NewRequest("POST", "http://"+s.host+"/api/"+route, strings.NewReader(body))
				req.Header.Set("Origin", "http://"+s.host)
				req.Header.Set("X-OpenDive", s.token)
				switch change {
				case "origin":
					req.Header.Set("Origin", "https://example.invalid")
				case "host":
					req.Host = "example.invalid"
				case "missing-token":
					req.Header.Del("X-OpenDive")
				case "wrong-token":
					req.Header.Set("X-OpenDive", secret())
				case "method":
					req.Method = http.MethodGet
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != code || s.last.Load() != 0 || s.detached.Load() || strings.Contains(rec.Body.String(), s.token) {
					t.Fatalf("unsafe response or state change, HTTP %d", rec.Code)
				}
				if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
					t.Error("missing browser protection")
				}
			})
		}
	}
}

func TestFramePollingCost(t *testing.T) {
	s := windowStream{info: StreamInfo{Active: true, Seq: 1}, frame: bytes.Repeat([]byte{1}, 1<<20)}
	if allocs := testing.AllocsPerRun(1000, func() {
		if _, frame := s.Latest(1); frame != nil {
			t.Fatal("duplicate frame delivered")
		}
	}); allocs != 0 {
		t.Errorf("idle poll allocated %.1f objects", allocs)
	}
}

func BenchmarkFramePoll(b *testing.B) {
	s := windowStream{info: StreamInfo{Active: true, Seq: 1}, frame: make([]byte, 1<<20)}
	b.ReportAllocs()
	for b.Loop() {
		s.Latest(1)
	}
}

func BenchmarkVoicePrivacy(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		privateTurn("", "describe the sky", "OpenDive what about tomorrow")
	}
}

func BenchmarkConsoleStatus(b *testing.B) {
	s := service{ctx: b.Context()}
	b.ReportAllocs()
	for b.Loop() {
		s.status()
	}
}
