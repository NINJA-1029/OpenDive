package main

import (
	"context"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestVoiceEventBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	// Compile the real callback bridge without opening a capture device.
	script := speechSetup + speechEvents + `
[OpenDiveEvents]::Emit("partial","hello")
[OpenDiveEvents]::Emit("final","hello there")
`
	var events []string
	err := readPhrases(ctx, script, func(line string) { events = append(events, line) })
	if err != nil || len(events) != 2 || events[0] != "partial|hello" || events[1] != "final|hello there" {
		t.Fatal(events, err)
	}
}
func TestIslandDestination(t *testing.T) {
	for vendor, want := range map[string]string{
		"offline":                              "Commands only",
		"":                                     "Commands only",
		"local":                                "OpenDive → Local server",
		"openai":                               "OpenDive → OpenAI",
		"responses":                            "OpenDive → OpenAI",
		"codex":                                "OpenDive → Codex CLI",
		"anthropic":                            "OpenDive → Anthropic",
		"gemini":                               "OpenDive → Gemini",
		"openrouter":                           "OpenDive → OpenRouter",
		"https://example.invalid/?key=private": "Check settings",
	} {
		if got := islandDestination(vendor); got != want {
			t.Errorf("islandDestination(%q) = %q, want %q", vendor, got, want)
		}
	}
}

func TestIslandSurface(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := syscall.UTF16PtrFromString("STATIC")
	h, _, _ := winUI.NewProc("CreateWindowExW").Call(0x08080088, uintptr(unsafe.Pointer(name)), 0, 0x80000100, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("no window")
	}
	defer winUI.NewProc("DestroyWindow").Call(h)
	for _, phase := range []string{"Starting", "Listening", "Hearing", "Thinking", "Speaking"} {
		for _, vendor := range []string{"offline", "responses", "local", "openrouter"} {
			if err := paintIsland(h, winPoint{10, 10}, winPoint{246, 46}, phase, vendor, time.Now()); err != nil {
				t.Fatal(phase, vendor, err)
			}
		}
	}
}

func TestPlaybackReuseAndInterruption(t *testing.T) {
	// Run the real worker protocol without needing a playback device.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	script := strings.Replace(playbackScript, "$voice=[System.Speech.Synthesis.SpeechSynthesizer]::new()", "$voice=[IO.MemoryStream]::new()", 1)
	script = strings.Replace(script, "$voice.Speak([string]$text)", `if ($text -eq 'long') { Start-Sleep 8 } elseif ($text -ne 'hello') { exit 1 }`, 1)
	p := voicePlayer{parent: ctx, script: script}
	defer p.close()
	if err := p.play(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	cmd := p.cmd
	if err := p.play(ctx, "hello"); err != nil || cmd != p.cmd {
		t.Fatal("worker was not reused", err)
	}
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if err := p.play(short, "long"); err != context.DeadlineExceeded || p.cmd != nil {
		t.Fatal("stale playback", err)
	}
	if err := p.play(ctx, "hello"); err != nil {
		t.Fatal("playback failed after interruption", err)
	}
}
