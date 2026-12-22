package main

import (
	"context"
	"testing"
)

func TestRememberLocalAccess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	s := trayFixture(t)
	s.resident.Store(true)
	s.access = &accessControl{}
	_, err := s.islandCall(t.Context(), islandMessage{Op: "access", Remember: true, Session: true, Mic: true, Window: true, Input: true, Qwen: true, Pixels: true})
	if err != nil {
		t.Fatal(err)
	}
	blocked := &accessControl{check: func(permissions) bool { return false }}
	blocked.restoreIslandAccess()
	if blocked.current.Load() != nil {
		t.Fatal("restored on protected screen")
	}
	s.access = &accessControl{}
	s.access.restoreIslandAccess()
	g := s.access.read()
	if !g.remembered || !g.session || !g.Window || !g.Input || !g.Mic || g.MCP || !s.access.sends(localQwen(), true) {
		t.Fatal("incorrect restored permissions")
	}
	_, err = s.islandCall(t.Context(), islandMessage{Op: "access", Session: true, Epoch: s.stopEpoch.Load()})
	if err != nil {
		t.Fatal(err)
	}
	s.access.restoreIslandAccess()
	if s.access.current.Load() != nil {
		t.Fatal("revocation did not persist")
	}
}

func TestIslandLocalShareSkipsOnlyFrameReview(t *testing.T) {
	s := trayFixture(t)
	s.resident.Store(true)
	s.access = &accessControl{}
	s.access.current.Store(&grantSet{session: true, destination: localQwen(), permissions: permissions{Window: true, Input: true, Pixels: true, Text: true}})
	f := setupFixture()
	s.app.fx = s.guardEffects(f.fx)
	v, err := s.islandCall(t.Context(), islandMessage{Op: "start", ID: "editor", Goal: "find the menu", Vision: true})
	if err != nil {
		t.Fatal(err)
	}
	if v.(reply).Phase != "approve" || f.sent != 1 || len(f.actions) != 0 {
		t.Fatal("expected one frame and pending action approval", v)
	}
}

func TestPrimaryScreenRequiresLiveLocalGrant(t *testing.T) {
	s := trayFixture(t)
	s.access = &accessControl{}
	old := primaryImage
	defer func() { primaryImage = old }()
	read, source, inspect := readDesktop, readSourceNow, inspectControls
	defer func() { readDesktop, readSourceNow, inspectControls = read, source, inspect }()
	readDesktop = func() (desktopState, error) { return desktopState{focus: "w"}, nil }
	readSourceNow = func(string) (readSource, error) { return readSource{Window: Window{Width: 80, Height: 80}}, nil }
	inspectControls = func(context.Context, readSource, readQuery) (observation, error) {
		return observation{State: "region", Bounds: [4]int{10, 10, 20, 20}}, nil
	}
	calls := 0
	primaryImage = func(context.Context, *service, *grantSet) ([]byte, error) {
		calls++
		s.access.current.Store(nil)
		return []byte("frame"), nil
	}
	m := islandMessage{Goal: "describe this screen", ID: "primary", Vision: true}
	if _, err := s.regionQuestion(t.Context(), m); err == nil || calls != 0 {
		t.Fatal("captured without permission")
	}
	s.access.current.Store(&grantSet{session: true, destination: localQwen(), permissions: permissions{Window: true, Pixels: true, Text: true}})
	if _, err := s.regionQuestion(t.Context(), m); err != needAccess || calls != 1 {
		t.Fatal("did not stop after revocation", err)
	}
}
