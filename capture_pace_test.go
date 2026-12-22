//go:build go1.25

package main

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestAdaptiveCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s windowStream
		var counter atomic.Int32
		var moving atomic.Bool
		var slow atomic.Bool
		fx := streamFixture(func(ctx context.Context, _ string) ([]byte, error) {
			counter.Add(1)
			if slow.Load() {
				time.Sleep(750 * time.Millisecond)
			}
			if moving.Load() {
				return []byte{byte(counter.Load())}, nil
			}
			return []byte{1}, nil
		})
		time.Sleep(time.Minute)
		if counter.Load() != 0 {
			t.Fatal("idle capture")
		}
		if _, e := s.Snapshot(t.Context(), fx, "a"); e != nil || counter.Load() != 1 {
			t.Fatal(e)
		}
		if e := s.Start(t.Context(), fx, "a", 5); e != nil {
			t.Fatal(e)
		}
		time.Sleep(12 * time.Second)
		synctest.Wait()
		static := counter.Load() - 1
		if static > 10 || static < 4 {
			t.Fatal("static", static)
		}
		moving.Store(true)
		time.Sleep(12 * time.Second)
		synctest.Wait()
		video := counter.Load() - static - 1
		if video < 10 || video > 30 {
			t.Fatal("video", video)
		}
		slow.Store(true)
		before := counter.Load()
		time.Sleep(4 * time.Second)
		synctest.Wait()
		s.Stop()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if counter.Load()-before > 6 || s.Status().Active {
			t.Fatal("backlog")
		}
		t.Logf("static %d, video %d, slow %d", static, video, counter.Load()-before)
	})
}
func TestScrollSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := samplePace{period: 200 * time.Millisecond, last: time.Now()}
		for i := range 8 {
			gap := p.settle(time.Now())
			if gap != min(220*time.Millisecond, time.Duration(8-i)*100*time.Millisecond) {
				t.Fatal(i, gap)
			}
			time.Sleep(100 * time.Millisecond)
		}
		if p.settle(time.Now()) != 0 {
			t.Fatal("unbounded scrolling")
		}
	})
}
