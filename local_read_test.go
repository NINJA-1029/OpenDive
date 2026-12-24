package main

import (
	"context"
	"errors"
	"testing"
)

func readFixture(t *testing.T) *service {
	s := trayFixture(t)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{session: true, permissions: permissions{Window: true}})
	prev, inspect := readSourceNow, inspectControls
	t.Cleanup(func() { readSourceNow, inspectControls = prev, inspect })
	readSourceNow = func(string) (readSource, error) { return readSource{Window: Window{ID: "one", Title: "Export"}}, nil }
	s.raw.plan = func(context.Context, Provider, string, []byte, []Action) (Action, error) {
		t.Fatal("unexpected provider")
		return Action{}, nil
	}
	return s
}
func TestScopedControlRead(t *testing.T) {
	s := readFixture(t)
	inspectControls = func(ctx context.Context, src readSource, q readQuery) (observation, error) {
		if _, ok := ctx.Deadline(); !ok || q.Label != "save" {
			t.Fatal(q)
		}
		return observation{State: "disabled"}, nil
	}
	if v, err := s.islandCall(t.Context(), islandMessage{Op: "start", Goal: "Is the Save button enabled?"}); err != nil || v.(reply).Label != "The button is disabled." || s.access.read().Input {
		t.Fatal(v, err)
	}
	if got := s.localScreen(t.Context(), screenIntent("OpenDive, is the save button enabled?")); got != "The button is disabled." {
		t.Fatal(got)
	}
	for _, q := range []string{"password", "otp", "secret"} {
		if _, err := s.readLocal(t.Context(), "", readQuery{"label", q}); err == nil {
			t.Fatal("protected label")
		}
	}
	inspectControls = func(context.Context, readSource, readQuery) (observation, error) {
		s.access.current.Store(nil)
		return observation{State: "enabled"}, nil
	}
	if _, err := s.readLocal(t.Context(), "", readQuery{"button", "save"}); !errors.Is(err, needAccess) {
		t.Fatal(err)
	}
}
