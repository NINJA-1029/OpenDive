package main

import (
	"context"
	"testing"
	"time"
)

func TestNativeStopReapsSpeechProcess(t *testing.T) {
	// Use the native reader with a synthetic readiness event. The worker
	// then blocks on purpose so only cancellation can complete the test.
	const script = `
[Console]::WriteLine([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('ready')))
[Console]::Out.Flush()
Start-Sleep -Seconds 60
`
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s := &service{ctx: t.Context()}
	v := &conversation{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	s.assistant.current = v
	s.assistant.state = voiceStatus{Active: true}
	ready := make(chan string, 1)
	var err error
	go func() {
		defer close(v.done)
		err = readPhrases(ctx, script, func(msg string) { ready <- msg })
	}()
	select {
	case msg := <-ready:
		if msg != "ready" {
			t.Fatal(msg)
		}
	case <-v.done:
		t.Fatal("speech process exited before stop", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s.stop(true)
	awaitVoice(t, v.done)
	if err != context.Canceled {
		t.Fatal("speech process was not canceled", err)
	}
	if !s.status().(map[string]any)["stopped"].(bool) {
		t.Fatal("native stop was not reported to console")
	}
}
