package main

import (
	"context"
	"errors"
	"testing"
	"time"
	"unsafe"
)

// Exercise the real streaming process without requesting a microphone.
func TestContinuousPipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const fixture = "function CheckContinuous {" + continuousScript + "}\nfunction CheckHeld {" + heldScript + "}\n" + `
$writer=[Console]::OpenStandardOutput()
foreach ($msg in @("Open Dive scroll down","OpenDive stop")) {
    $line=[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($msg)) + [char]10
    $data=[Text.Encoding]::ASCII.GetBytes($line)
    $writer.Write($data,0,$data.Length)
    $writer.Flush()
}
`
	var phrases []string
	err := readPhrases(ctx, fixture, func(phrase string) { phrases = append(phrases, phrase) })
	if err != nil || len(phrases) != 2 || phrases[0] != "Open Dive scroll down" || phrases[1] != "OpenDive stop" {
		t.Fatalf("phrases %q, error %v", phrases, err)
	}
}
func TestHoldAudioCancellation(t *testing.T) {
	if unsafe.Sizeof(waveBuffer{}) != 48 || unsafe.Offsetof(pcmFormat{}.extra) != 16 {
		t.Fatal("invalid WinMM layout")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := holdSpeech(ctx, make(chan struct{})); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := continuousSpeech(ctx, func(string) { t.Error("unexpected phrase") }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	close(closed)
	if audio, err := captureHold(context.Background(), closed); err != nil || audio != nil {
		t.Fatal("captured after release")
	}
}
