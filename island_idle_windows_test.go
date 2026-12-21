package main

import "testing"

func TestBackgroundIslandWait(t *testing.T) {
	if active := islandWaitMS(true); active == 0 || active > 32 {
		t.Fatalf("active interval %d ms", active)
	}
	if idle := islandWaitMS(false); idle < 100 || idle > 150 {
		t.Fatalf("idle interval %d ms", idle)
	}
}
