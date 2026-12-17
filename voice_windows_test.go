package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Parse the production scripts, then exercise the same text pipe without
// activating a microphone or speakers on the Windows test runner.
func TestSpeechPipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const probe = "function CheckDictation {" + dictateScript + "}\nfunction CheckSpeech {" + replyScript + "}\n" + readSpeechText + `
$bytes = [Text.Encoding]::UTF8.GetBytes($plain)
[Console]::OpenStandardOutput().Write($bytes, 0, $bytes.Length)
`
	input := "தமிழ் ✨ 🐋\r\n$(exit 99) ' \" $env:COMPUTERNAME"
	out, err := voiceProcess(ctx, probe, input)
	if err != nil {
		t.Fatal(err)
	}
	if out != input {
		t.Fatalf("speech pipe altered plain text: %q", out)
	}
}

func TestVoiceCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := listen(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("listen returned %v", err)
	}
	if err := speak(ctx, "test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("speak returned %v", err)
	}
}

func TestTalkShortcutShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	returned := make(chan struct{})
	go func() { defer close(returned); watchTalk(ctx, func() {}) }()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("hotkey registration did not exit")
	}
}
