package main

import "testing"

func TestIslandInstanceHandoff(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		background, current, retry bool
		want                       string
	}{
		{"older copy quits", false, false, true, "acquire release reveal retry acquire release "},
		{"cancel", false, false, false, "acquire release reveal retry "},
		{"already running", false, true, false, "acquire release reveal "},
		{"sign-in", true, false, true, "acquire release "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := ""
			busy := true
			acquired, err := claimDesktop(tc.background, func() (func(), bool, error) {
				log += "acquire "
				return func() { log += "release " }, busy, nil
			}, func() bool { log += "reveal "; return tc.current }, func() bool { log += "retry "; busy = false; return tc.retry })
			if err != nil {
				t.Fatal(err)
			}
			if acquired != nil {
				acquired()
			}
			if log != tc.want {
				t.Fatalf("launch order %q", log)
			}
		})
	}
}
