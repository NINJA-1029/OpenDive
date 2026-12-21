package main

import (
	"testing"
	"time"
)

func TestSessionAccessLifetime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	s := trayFixture(t)
	s.detached.Store(true)
	s.resident.Store(true)
	s.access = &accessControl{}
	grant := func() {
		_, err := s.islandCall(t.Context(), islandMessage{Op: "access", Session: true, Epoch: s.stopEpoch.Load(), Mic: true, Input: true, Window: true, Qwen: true, Pixels: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	if s.access.read().Mic {
		t.Fatal("active before consent")
	}
	grant()
	g := s.access.read()
	if !g.validAt(time.Now().Add(365*24*time.Hour)) || !g.until.IsZero() || !g.Mic || !g.Window || !g.Input || g.MCP || !s.access.sends(localQwen(), true) {
		t.Fatal("bad session scope")
	}
	if _, err := s.islandCall(t.Context(), islandMessage{Op: "stop"}); err != nil || s.access.read() != g {
		t.Fatal("stop lost access", err)
	}
	if _, err := s.islandCall(t.Context(), islandMessage{Op: "access", Epoch: s.stopEpoch.Load()}); err != nil || s.access.current.Load() != nil {
		t.Fatal("revoke failed", err)
	}
	grant()
	s.trayAction("lock")
	if s.access.current.Load() != nil {
		t.Fatal("session survived lock")
	}
	s.trayAction("unlock")
	grant()
	s.trayAction("quit")
	if s.access.current.Load() != nil {
		t.Fatal("grant survived quit")
	}
}

func TestAutomaticMicChoice(t *testing.T) {
	built := micRoute{id: 0, name: "Microphone Array"}
	usb := micRoute{id: 1, name: "USB audio", headset: true}
	bt := micRoute{id: 2, name: "Galaxy Buds Hands-Free"}
	for _, tc := range []struct {
		list            []micRoute
		preferred, want uintptr
	}{
		{nil, 0, waveMapper},
		{[]micRoute{built}, 0, waveMapper},
		{[]micRoute{built, usb}, 0, 1},
		{[]micRoute{built, bt}, 0, 2},
		{[]micRoute{built, usb, bt}, 2, 2},
		{[]micRoute{built, {id: 1, name: "AirPods"}}, 0, 1},
		{[]micRoute{built, {id: 1, name: "Webcam"}}, 0, waveMapper},
	} {
		if got := chooseRoute(tc.list, tc.preferred); got.id != tc.want {
			t.Fatalf("%v got %v want %d", tc.list, got, tc.want)
		}
	}
}
