package main

import "testing"

func TestAppResolution(t *testing.T) {
	l, r := display{X: -1920, DPI: 144}, display{DPI: 96}
	apps := []appChoice{{"a", "chrome.exe", r}, {"b", "chrome.exe", l}}
	for q, want := range map[string]string{"switch to the browser on my left": "b", "focus chrome on my right": "a", "go back to the previous app": "b", "focus browser": ""} {
		id, e := chooseApp(switchReference(q), "a", apps, []display{l, r})
		if id != want || (e != nil) != (want == "") {
			t.Fatal(q, id, e)
		}
	}
}
