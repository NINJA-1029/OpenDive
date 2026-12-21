//go:build go1.25

package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

// Simulate switching between two capture sources while inference is pending.
// Advancing fake time flushes the real capture loop and watcher without a
// desktop, microphone, network request, or a timing-sensitive goroutine count.
func TestBackgroundSessionCycles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := trayFixture(t)
		grabs, calls, finished := 0, 0, 0
		s.raw = streamFixture(func(ctx context.Context, id string) ([]byte, error) {
			grabs++
			return []byte(id), nil
		})
		s.app.fx.plan = func(ctx context.Context, _ Provider, _ string, img []byte, _ []Action) (Action, error) {
			calls++
			<-ctx.Done()
			finished++
			return Action{}, ctx.Err()
		}
		for cycle := range 100 {
			v := fakeTrayVoice(t, s)
			s.trayAction("pause")
			awaitVoice(t, v.done)
			if s.assistant.status().Active || s.audio.workers.pending() != nil {
				t.Fatal("audio session survived pause")
			}
			id := []string{"a", "b"}[cycle%2]
			if err := s.stream.Start(s.ctx, s.raw, id, 5); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			if _, frame := s.stream.Latest(0); string(frame) != id {
				t.Fatal("stale or missing capture")
			}
			r := visual()
			r.Mode, r.ID = "preview", id
			if err := s.startWatch(r); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			if calls != cycle+1 {
				t.Fatal("missing or duplicate inference")
			}
			s.stop(false)
			time.Sleep(time.Second)
			synctest.Wait()
			if finished != calls || grabs != cycle+1 || s.watch.status().Active || s.stream.Status().Active {
				t.Fatalf("capture or inference survived stop at cycle %d", cycle)
			}
			if s.stream.frame != nil || s.stream.current != nil || len(s.stream.gate()) != 0 || s.watch.stopFn != nil || s.assistant.current != nil {
				t.Fatalf("session retained resources at cycle %d", cycle)
			}
		}
	})
}

func TestBackgroundMonitorCadence(t *testing.T) {
	s := trayFixture(t)
	idle := s.monitorInterval()
	if idle != time.Second {
		t.Fatalf("unexpected idle cadence %v", idle)
	}
	active := func(label string) {
		t.Helper()
		if delay := s.monitorInterval(); delay != 35*time.Millisecond {
			t.Errorf("%s cadence %v delays Escape", label, delay)
		}
	}
	s.barActive.Add(1)
	active("floating bar")
	s.barActive.Add(-1)
	s.activity.running = "fixture"
	active("task")
	s.activity.running = ""
	s.activity.ticket = "approval"
	active("pending review")
	s.activity.ticket = ""
	s.probeCancel = func() {}
	active("model check")
	s.probeCancel = nil
	finish := s.audio.workers.begin()
	active("dictation")
	finish()
	s.stream.info.Active = true
	active("Live")
	s.stream.info.Active = false
	s.assistant.state = voiceStatus{Active: true, Phase: "Listening"}
	active("voice")
	s.assistant.state = voiceStatus{}
	if s.monitorInterval() != idle {
		t.Fatal("stopped session still polling at active cadence")
	}
}

func TestBackgroundGrantDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := trayFixture(t)
		s.access = &accessControl{}
		s.access.current.Store(&grantSet{session: true})
		if got := s.monitorInterval(); got != time.Second {
			t.Fatalf("session grant caused idle polling at %v", got)
		}
		s.access.current.Store(&grantSet{until: time.Now().Add(1500 * time.Millisecond)})
		for _, want := range []time.Duration{time.Second, 500 * time.Millisecond, 0} {
			if got := s.monitorInterval(); got != want {
				t.Fatalf("idle interval %v, want %v to respect access expiry", got, want)
			}
			time.Sleep(want)
		}
	})
}

func TestBackgroundWakeCoalescing(t *testing.T) {
	s := trayFixture(t)
	s.monitorWake = make(chan struct{}, 1)
	for range 1000 {
		s.wakeMonitor()
	}
	if len(s.monitorWake) != 1 {
		t.Fatal("lost or queued redundant notifications")
	}
	<-s.monitorWake
	s.wakeMonitor()
	if len(s.monitorWake) != 1 {
		t.Fatal("next transition failed to notify")
	}
}

func BenchmarkBackgroundMonitor(b *testing.B) {
	for _, phase := range []string{"Idle", "Listening", "Speaking", "Live"} {
		b.Run(phase, func(b *testing.B) {
			s := service{ctx: b.Context()}
			switch phase {
			case "Listening", "Speaking":
				s.assistant.state = voiceStatus{Active: true, Phase: phase}
			case "Live":
				s.stream.info.Active = true
			}
			b.ReportAllocs()
			for b.Loop() {
				s.monitorInterval()
			}
			b.ReportMetric(float64(time.Second)/float64(s.monitorInterval()), "scheduled-ticks/s")
		})
	}
}
