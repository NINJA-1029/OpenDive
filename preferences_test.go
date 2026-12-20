package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func isolatedPreferences(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "AppData", "HOME"} {
		t.Setenv(key, dir)
	}
	config, err := os.UserConfigDir()
	if err != nil || !strings.EqualFold(filepath.Clean(config), filepath.Clean(dir)) {
		t.Fatal("could not isolate configuration")
	}
	return filepath.Join(dir, "OpenDive", "preferences.json")
}

func TestPreferencesRestartAndReset(t *testing.T) {
	path := isolatedPreferences(t)
	defaults := savedPreferences{Speed: "balanced", AutoFloat: true}
	check := func(s *service, op string, r request, want savedPreferences) {
		t.Helper()
		got, err := s.dispatch(t.Context(), op, r)
		if err != nil || got != want {
			t.Fatalf("unexpected %s result", op)
		}
	}
	s := trayFixture(t)
	check(s, "preferences", request{}, defaults)
	marker := secret()
	r := request{Speed: "fast", AutoFloat: false, Cloud: true, StartAtLogin: true, CloseToTray: true, Instructions: marker, Goal: marker, Text: marker, Provider: Provider{Vendor: "local", Key: marker, Model: marker, Endpoint: marker}}
	want := savedPreferences{Speed: "fast", AutoFloat: false}
	check(s, "savePreferences", r, want)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var disk map[string]any
	if json.Unmarshal(raw, &disk) != nil || len(disk) != 2 || disk["speed"] != "fast" || disk["autoFloat"] != false || strings.Contains(string(raw), marker) {
		t.Fatal("persistence exceeded the preference allowlist")
	}
	if s.startAtLogin.Load() || s.closeToTray.Load() || s.assistant.status().Active {
		t.Fatal("saving preferences granted extra consent")
	}
	s = trayFixture(t)
	check(s, "preferences", request{}, want)
	if _, err = s.dispatch(t.Context(), "savePreferences", request{Speed: marker}); err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("invalid speed accepted or echoed")
	}
	check(s, "preferences", request{}, want)
	check(s, "savePreferences", request{Speed: "deliberate", AutoFloat: true}, savedPreferences{Speed: "deliberate", AutoFloat: true})
	check(s, "resetPreferences", request{}, defaults)
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reset left configuration on disk")
	}
	check(trayFixture(t), "preferences", request{}, defaults)
}

func TestPreferencesCorruptFile(t *testing.T) {
	path := isolatedPreferences(t)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{`{`, `{"speed":"invalid","autoFloat":false}`, `{"speed":"fast","autoFloat":false,"cloud":true}`, `{"speed":"fast","autoFloat":false}{}`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := trayFixture(t).dispatch(t.Context(), "preferences", request{})
		if err != nil || got != (savedPreferences{Speed: "balanced", AutoFloat: true}) {
			t.Fatal("loaded corrupt or unrecognized preferences")
		}
	}
}

func TestProviderProbe(t *testing.T) {
	path := isolatedPreferences(t)
	s := trayFixture(t)
	marker, key := secret(), secret()
	s.raw.capture = func(context.Context, string) ([]byte, error) {
		t.Error("probe captured the screen")
		return nil, errors.New("unexpected capture")
	}
	s.app.fx.capture = s.raw.capture
	s.activity.jobs = []taskStatus{{Goal: marker, Result: marker}}
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		raw, err := io.ReadAll(r.Body)
		body := string(raw)
		if err != nil || !json.Valid(raw) || r.URL.Path != "/v1/chat/completions" || r.Method != "POST" {
			t.Error("incorrect probe request")
		}
		for _, forbidden := range []string{marker, key, "data:image/", "image_url", "past_actions"} {
			if strings.Contains(body, forbidden) {
				t.Error("probe leaked data")
			}
		}
		var payload struct {
			Model    string
			Messages []json.RawMessage
		}
		if json.Unmarshal(raw, &payload) != nil || len(payload.Messages) == 0 || !strings.Contains(body, "Connection test") {
			t.Error("probe is missing the synthetic prompt")
		}
		if payload.Model == "nokey" {
			if r.Header.Get("Authorization") != "" {
				t.Error("previous credential reused")
			}
		} else if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("missing credential")
		}
		switch payload.Model {
		case "action":
			io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"click\",\"x\":1,\"y\":2}"}}]}`)
		case "missing":
			http.Error(w, marker, http.StatusNotFound)
		case "rejected":
			http.Error(w, marker, http.StatusUnauthorized)
		case "quota":
			http.Error(w, marker, http.StatusTooManyRequests)
		default:
			fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"done\",\"text\":\"%s\"}"}}]}`, marker)
		}
	}))
	defer server.Close()
	for _, model := range []string{"connected", "action", "missing", "rejected", "quota", "nokey", "bad model"} {
		t.Run(model, func(t *testing.T) {
			r := request{Provider: Provider{Vendor: "local", Endpoint: server.URL, Model: model, Key: key}, Goal: marker, Context: marker, Instructions: marker, Text: marker}
			if model == "nokey" {
				r.Provider.Key = ""
			}
			before := hits.Load()
			got, err := s.dispatch(t.Context(), "testProvider", r)
			if (err == nil) != (model == "connected" || model == "nokey") {
				t.Fatal("incorrect connection result")
			}
			if model == "bad model" {
				if hits.Load() != before {
					t.Fatal("invalid settings caused traffic")
				}
			} else if hits.Load() != before+1 {
				t.Fatal("expected exactly one request")
			}
			result := fmt.Sprint(got, err)
			if strings.Contains(result, marker) || strings.Contains(result, key) {
				t.Fatal("provider text or credential exposed")
			}
		})
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("test persisted preferences")
	}
	if len(s.activity.jobs) != 1 || s.assistant.status().Active {
		t.Fatal("probe changed session activity")
	}
}

func TestProviderProbeCancellation(t *testing.T) {
	isolatedPreferences(t)
	for _, op := range []string{"stop", "resetPreferences", "detach"} {
		t.Run(op, func(t *testing.T) {
			s := trayFixture(t)
			started, disconnected := make(chan struct{}), make(chan struct{})
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) != 1 {
					t.Error("parallel probe reached model")
					w.WriteHeader(429)
					return
				}
				io.Copy(io.Discard, r.Body)
				close(started)
				<-r.Context().Done()
				close(disconnected)
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := request{Provider: Provider{Vendor: "local", Model: "test", Endpoint: server.URL}}
			done := make(chan error, 1)
			go func() { _, err := s.dispatch(ctx, "testProvider", r); done <- err }()
			awaitVoice(t, started)
			if _, err := s.dispatch(ctx, "testProvider", r); err == nil {
				t.Fatal("concurrent probe allowed")
			}
			s.closeToTray.Store(true)
			if _, err := s.dispatch(ctx, op, request{}); err != nil {
				t.Fatal(err)
			}
			if awaitVoice(t, done) == nil {
				t.Fatal("cancelled probe succeeded")
			}
			awaitVoice(t, disconnected)
		})
	}
}
