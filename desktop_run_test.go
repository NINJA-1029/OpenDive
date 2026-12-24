package main

import (
	"context"
	"testing"
)

func desktopFixture(t *testing.T) (*service, *fixture) {
	t.Helper()
	s := trayFixture(t)
	s.resident.Store(true)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{session: true, destination: localQwen(), permissions: permissions{Window: true, Input: true, Pixels: true, Text: true}})
	f := setupFixture()
	s.raw = s.guardEffects(f.fx)
	read, target, image := readDesktop, desktopTarget, primaryImage
	t.Cleanup(func() { readDesktop, desktopTarget, primaryImage = read, target, image })
	readDesktop = func() (desktopState, error) { return desktopState{focus: "editor"}, nil }
	desktopTarget = func(d desktopState, a Action, screen bool) (string, Action, error) { return d.focus, a, nil }
	primaryImage = func(context.Context, *service, *grantSet) ([]byte, error) { f.captures++; return f.pixels, nil }
	return s, f
}

func TestDesktopAutomaticLoop(t *testing.T) {
	s, f := desktopFixture(t)
	f.fx.plan = func(ctx context.Context, p Provider, goal string, b []byte, h []Action) (Action, error) {
		if p != localQwen() || ctx.Value(desktopContext{}) != true {
			t.Fatal("wrong planner")
		}
		if len(h) == 0 {
			return f.next, nil
		}
		return Action{Kind: "done", Text: "Finished"}, nil
	}
	s.raw = s.guardEffects(f.fx)
	v, err := s.islandCall(t.Context(), islandMessage{Op: "start", ID: "primary", Vision: true, Goal: "find the menu"})
	if err != nil {
		t.Fatal(err)
	}
	if v.(reply).Ticket != "" || v.(reply).Label != "Finished" || len(f.actions) != 1 || f.captures != 3 || s.activity.running != "" {
		t.Fatal(v, f.actions, f.captures)
	}
}

func TestDesktopStopsBeforeInput(t *testing.T) {
	for _, reason := range []string{"revoke", "stop", "focus", "target"} {
		t.Run(reason, func(t *testing.T) {
			s, f := desktopFixture(t)
			f.fx.plan = func(context.Context, Provider, string, []byte, []Action) (Action, error) {
				switch reason {
				case "revoke":
					s.access.current.Store(nil)
				case "stop":
					s.stop(true)
				case "focus":
					old := readDesktop
					readDesktop = func() (desktopState, error) { state, err := old(); state.focus += "x"; return state, err }
				case "target":
					desktopTarget = func(desktopState, Action, bool) (string, Action, error) { return "", Action{}, needAccess }
				}
				return f.next, nil
			}
			s.raw = s.guardEffects(f.fx)
			_, err := s.runDesktop(t.Context(), islandMessage{Goal: "find the menu"})
			if err == nil || len(f.actions) != 0 {
				t.Fatal(err, f.actions)
			}
		})
	}
}

func TestDesktopLocalCommand(t *testing.T) {
	s, f := desktopFixture(t)
	_, err := s.islandCall(t.Context(), islandMessage{Op: "start", ID: "primary", Vision: true, Goal: "scroll down"})
	if err != nil || f.captures != 0 || len(f.actions) != 1 || f.actions[0] != "editor drive scroll" {
		t.Fatal(err, f.actions)
	}
}
func TestDesktopRoutineOpenWithoutForeground(t *testing.T) {
	s, f := desktopFixture(t)
	readDesktop = func() (desktopState, error) { return desktopState{}, staleDesktop }
	answer, err := s.runDesktop(context.Background(), islandMessage{Goal: "open settings"})
	if err != nil || answer != "Open settings" || f.captures != 0 || len(f.actions) != 1 || f.actions[0] != " drive open" {
		t.Fatal(answer, err, f.captures, f.actions)
	}
}

func TestDesktopNonRoutineOpenNeedsForeground(t *testing.T) {
	s, f := desktopFixture(t)
	readDesktop = func() (desktopState, error) { return desktopState{}, staleDesktop }
	_, err := s.runDesktop(context.Background(), islandMessage{Goal: "open https://example.com"})
	if err == nil || len(f.actions) != 0 {
		t.Fatal(err, f.actions)
	}
}

func TestDesktopRoutineOpenRequiresGrant(t *testing.T) {
	s, f := desktopFixture(t)
	s.access.current.Store(&grantSet{})
	_, err := s.runDesktop(context.Background(), islandMessage{Goal: "open settings"})
	if err == nil || len(f.actions) != 0 {
		t.Fatal(err, f.actions)
	}
}

func TestDesktopReplansFocus(t *testing.T) {
	s, f := desktopFixture(t)
	plans := 0
	var targeted []Action
	desktopTarget = func(d desktopState, a Action, _ bool) (string, Action, error) {
		targeted = append(targeted, a)
		return d.focus, a, nil
	}
	f.fx.plan = func(_ context.Context, _ Provider, _ string, _ []byte, h []Action) (Action, error) {
		plans++
		if plans == 1 {
			readDesktop = func() (desktopState, error) { return desktopState{focus: "other"}, nil }
			a := f.next
			a.X = 100
			return a, nil
		}
		if len(h) == 0 {
			a := f.next
			a.X = 200
			return a, nil
		}
		return Action{Kind: "done", Text: "Finished"}, nil
	}
	s.raw = s.guardEffects(f.fx)
	answer, err := s.runDesktop(context.Background(), islandMessage{Goal: "find the menu"})
	if err != nil || answer != "Finished" || plans != 3 || len(targeted) != 1 || targeted[0].X != 200 || len(f.actions) != 1 {
		t.Fatal(answer, err, plans, targeted, f.actions)
	}
}

func TestDesktopRetriesTransientState(t *testing.T) {
	s, f := desktopFixture(t)
	reads := 0
	readDesktop = func() (desktopState, error) {
		reads++
		if reads == 1 {
			return desktopState{}, staleDesktop
		}
		return desktopState{focus: "editor"}, nil
	}
	f.fx.plan = func(_ context.Context, _ Provider, _ string, _ []byte, h []Action) (Action, error) {
		if len(h) == 0 {
			return f.next, nil
		}
		return Action{Kind: "done", Text: "Finished"}, nil
	}
	s.raw = s.guardEffects(f.fx)
	answer, err := s.runDesktop(context.Background(), islandMessage{Goal: "find the menu"})
	if err != nil || answer != "Finished" || reads < 3 || len(f.actions) != 1 {
		t.Fatal(answer, err, reads, f.actions)
	}
}
