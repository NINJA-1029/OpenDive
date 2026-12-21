package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWhisperSpeechGate(t *testing.T) {
	var g speechGate
	block := make([]byte, 1600)
	for i := 0; i < 22; i++ {
		level := 0.
		if i >= 3 && i < 9 {
			level = 1000
		}
		k, pcm := g.push(block, level)
		want := map[int]string{4: "start", 21: "decode"}[i]
		if k != want || k == "decode" && len(pcm) != 22*1600 {
			t.Fatalf("block %d: %q %d", i, k, len(pcm))
		}
	}
	for i := range 270 {
		k, _ := g.push(block, 900)
		if i == 239 && k != "uncertain" || i >= 240 && k != "" {
			t.Fatalf("unsafe tail at %d: %s", i, k)
		}
	}
	if parseWhisper([]byte(`{"transcription":[{"text":"click","tokens":[{"id":4,"p":0.1}]}]}`)).kind != "uncertain" {
		t.Fatal("accepted weak command")
	}
}

func TestWhisperStopJoinsWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	joined := make(chan struct{})
	capture := func(ctx context.Context, feed func([]byte) error) error {
		for i := range 18 {
			b := make([]byte, 1600)
			if i < 5 {
				for j := range b {
					b[j] = 8
				}
			}
			if err := feed(b); err != nil {
				return err
			}
		}
		cancel()
		return ctx.Err()
	}
	err := liveWhisper(ctx, capture, func(ctx context.Context, _ []byte) whisperResult {
		<-ctx.Done()
		close(joined)
		return whisperResult{kind: "final", text: "click"}
	}, func(k, v string) {
		if k == "final" {
			t.Fatal("stale speech")
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-joined:
	default:
		t.Fatal("returned before decoder stopped")
	}
}

// Optional integration fixture: 16 kHz mono S16LE saying "Open calculator".
func TestWhisperRuntime(t *testing.T) {
	exe := os.Getenv("OPENDIVE_TEST_CLI")
	if exe == "" {
		t.Skip("external whisper.cpp fixture")
	}
	raw, err := os.ReadFile(os.Getenv("OPENDIVE_TEST_AUDIO"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	audio := append(make([]byte, 6400), raw...)
	var heard string
	err = liveWhisper(ctx, func(ctx context.Context, feed func([]byte) error) error {
		for heard == "" {
			block := make([]byte, 1600)
			n := copy(block, audio)
			audio = audio[n:]
			if err := feed(block); err != nil {
				return err
			}
			if n == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		return nil
	}, func(ctx context.Context, b []byte) whisperResult {
		return decodeWhisper(ctx, "dist/voice/whisper", exe, b)
	}, func(k, v string) {
		if k == "final" {
			heard = v
		}
		if k == "uncertain" {
			t.Fatal("low confidence")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(heard)
	if _, _, ok := voicePlan(heard); !ok || normalizedSpeech(heard) != "open calculator" {
		t.Fatal(heard)
	}
}

type tagsTransport string

func (s tagsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.String() != ollamaBase+"/api/tags" || r.Method != "GET" || s == "" {
		return nil, errors.New("offline")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(s)))}, nil
}
func TestLocalQwen(t *testing.T) {
	for data, want := range map[tagsTransport]string{"": "Start Ollama", `{"models":[]}`: "ollama pull", `{"models":[{"name":"qwen3-vl:2b-instruct"}]}`: ""} {
		err := checkOllama(t.Context(), &http.Client{Transport: data})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("%s %v", data, err)
		}
	}
	p := localQwen()
	if checkProvider(p) != nil || modelQuestion("Open Dive, explain gravity.") == "" {
		t.Fatal("invalid provider or wake phrase")
	}
	for _, img := range [][]byte{nil, []byte("jpeg")} {
		req, err := modelRequest(t.Context(), p, conversationRules, []byte("{}"), img)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(req.Body)
		if req.URL.String() != ollamaBase+"/v1/chat/completions" || !strings.Contains(string(body), qwenModel) || strings.Contains(string(body), "image_url") != (img != nil) || !strings.Contains(string(body), "json_object") {
			t.Fatalf("%v %s", req.URL, body)
		}
	}
	s := trayFixture(t)
	s.access = &accessControl{}
	s.detached.Store(true)
	s.resident.Store(true)
	if _, err := s.islandCall(t.Context(), islandMessage{Op: "access", Qwen: true}); err != nil {
		t.Fatal(err)
	}
	if !s.access.sends(p, false) || s.access.sends(p, true) || s.access.read().Input || s.access.read().Mic {
		t.Fatal("incorrect local scope")
	}
}
