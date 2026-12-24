package main

import (
	"context"
	"image"
	"sync/atomic"
	"testing"
	"time"
)

func TestLocalLineEvidence(t *testing.T) {
	for _, word := range []string{"Ready", "Terminé", "सफल", "完了"} {
		for _, size := range []int{8, 14, 36} {
			line := localLine{word, [4]int{20, 30, 130, size}}
			q := readQuery{"label", normalizedSpeech(word)}
			o, e := matchLines(q, []localLine{line}, image.Rect(0, 0, 320, 200))
			if e != nil || o.Bounds != line.Bounds || o.State != "visible" {
				t.Fatal(word, e, o)
			}
		}
	}
	for _, line := range []localLine{{}, {"Ready", [4]int{5, 5, 2, 1}}, {"Ready", [4]int{30, 10, 200, 10}}, {"Password", [4]int{0, 0, 40, 10}}} {
		if _, e := matchLines(readQuery{"label", normalizedSpeech(line.Text)}, []localLine{line}, image.Rect(0, 0, 100, 100)); e == nil {
			t.Fatal(line)
		}
	}
}
func TestLocalFallbackOnly(t *testing.T) {
	s := readFixture(t)
	prev := readPixels
	t.Cleanup(func() { readPixels = prev })
	inspectControls = func(context.Context, readSource, readQuery) (observation, error) { return observation{}, nil }
	var calls atomic.Int32
	readPixels = func(ctx context.Context, src readSource, q readQuery, m []int) (observation, error) {
		calls.Add(1)
		return observation{State: "visible", Method: "OCR"}, nil
	}
	if o, err := s.readLocal(t.Context(), "", readQuery{"label", "ready"}); err != nil || o.Method != "OCR" {
		t.Fatal(o, err)
	}
	if _, e := s.readLocal(t.Context(), "", readQuery{"button", "ready"}); e == nil {
		t.Fatal("OCR cannot infer enabled state")
	}
	inspectControls = func(context.Context, readSource, readQuery) (observation, error) { return observation{}, needAccess }
	if _, e := s.readLocal(t.Context(), "", readQuery{"label", "ready"}); e == nil || calls.Load() != 1 {
		t.Fatal("protected or failed tree fell back")
	}
}
func TestCancelSlowRead(t *testing.T) {
	s := readFixture(t)
	inspectControls = func(ctx context.Context, _ readSource, _ readQuery) (observation, error) {
		<-ctx.Done()
		return observation{}, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if _, e := s.readLocal(ctx, "", readQuery{"label", "save"}); e == nil {
		t.Fatal("late result")
	}
}
