package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWakePhrase(t *testing.T) {
	for phrase, want := range map[string]string{
		"OpenDive scroll down.":    "scroll down.",
		" open DIVE, type Hi! ":    "type Hi!",
		"OPENDIVE: stop":           "stop",
		"Open Dive — type வணக்கம்": "type வணக்கம்",
		"Open Dive":                "", "OpenDive, ...": "", "OpenDiver please stop": "",
		"Please OpenDive save": "", "open drive click 5 5": "", "stop": "",
	} {
		got, matched := wakeCommand(phrase)
		if got != want || matched != (want != "") {
			t.Errorf("%q -> %q %t", phrase, got, matched)
		}
	}
}

func TestSpeechWaveFormat(t *testing.T) {
	good := monoWave([]byte{0, 1, 2, 3})
	if !validLocalWave(good) {
		t.Fatal("invalid generated WAV")
	}
	for i := 0; i < len(good); i++ {
		if validLocalWave(good[:i]) {
			t.Fatalf("accepted truncated header at %d", i)
		}
	}
	for _, i := range []int{0, 4, 8, 12, 16, 20, 22, 24, 28, 32, 34, 36, 40} {
		bad := bytes.Clone(good)
		bad[i] ^= 0xff
		if validLocalWave(bad) {
			t.Errorf("accepted corrupted wave header at %d", i)
		}
	}
	if validLocalWave(monoWave(nil)) || validLocalWave(monoWave([]byte{1})) {
		t.Fatal("empty or partial PCM sample accepted")
	}
}

func TestSpeechAddress(t *testing.T) {
	for _, addr := range []string{"https://127.0.0.1:5500", "http://127.0.0.1:5500/?next=a", "http://localhost:80@host.example:70", "http://host.example:7000/inference", "http://127.0.0.1:7000/forward", "http://127.0.0.1:7000/%2finference", "http://[::1]:8000/#abc"} {
		if _, err := localSpeechURL(addr); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	for addr, want := range map[string]string{
		"http://localhost:8080/v1":                      "http://127.0.0.1:8080/v1/audio/transcriptions",
		"http://[::1]:8100/inference":                   "http://[::1]:8100/inference",
		"http://127.0.0.1:8070/v1/audio/transcriptions": "http://127.0.0.1:8070/v1/audio/transcriptions",
	} {
		if got, err := localSpeechURL(addr); err != nil || got != want {
			t.Errorf("%s -> %s %v", addr, got, err)
		}
	}
}

func TestLocalWaveTranscription(t *testing.T) {
	sample := monoWave(make([]byte, 32000))
	var calls atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a redirect")
	}))
	defer remote.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.FormValue("response_format") != "json" {
			t.Error("expected a multipart POST")
		}
		if r.URL.Path == "/inference" {
			http.Redirect(w, r, remote.URL, 307)
			return
		}
		if r.URL.Path != "/v1/audio/transcriptions" || r.FormValue("model") != "whisper-1" {
			t.Error("unexpected transcription request")
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil || header.Filename != "speech.wav" || !bytes.Equal(data, sample) {
			t.Error("audio changed in transit")
		}
		_, _ = io.WriteString(w, `{"text":"  type தமிழ்  "}`)
	}))
	defer srv.Close()
	ctx := context.Background()
	text, err := transcribeLocal(ctx, srv.URL, sample)
	if err != nil || text != "type தமிழ்" {
		t.Fatalf("%q %v", text, err)
	}
	if _, err := transcribeLocal(ctx, srv.URL+"/inference", sample); err == nil {
		t.Fatal("accepted redirect")
	}
	if _, err := transcribeLocal(ctx, srv.URL, []byte("no audio")); err == nil {
		t.Fatal("accepted invalid audio")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := transcribeLocal(canceled, srv.URL, sample); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Error("unexpected server traffic")
	}
}
func TestLocalTranscriptLimits(t *testing.T) {
	for _, response := range []string{`{"text":""}`, `{"text":"secret"} extra`, strings.Repeat("z", 65537)} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, response) }))
		_, err := transcribeLocal(context.Background(), s.URL, monoWave([]byte{0, 1}))
		s.Close()
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("invalid response handling")
		}
	}
}

func TestMicrophoneShortcutsCannotBeInjected(t *testing.T) {
	for _, key := range []string{"ctrl+alt+space", "alt+ctrl+v", "ctrl+alt+v"} {
		for _, model := range []bool{true, false} {
			if validate(Action{Kind: "press", Key: key}, model) == nil {
				t.Errorf("accepted a microphone shortcut %q", key)
			}
		}
	}
}
