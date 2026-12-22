package main

import (
	"context"
	"errors"
	"strings"
)

var clarifyApp = errors.New("Which app and display should I use?")

type appChoice struct {
	id, app string
	display display
}
type desktopBinding struct{}

var switchApp = func(context.Context, desktopState, string, func() bool, *desktopState) error { return clarifyApp }

func switchReference(goal string) string {
	q := normalizedSpeech(goal)
	for _, prefix := range []string{"go back to ", "switch to ", "focus "} {
		if strings.HasPrefix(q, prefix) {
			return strings.TrimPrefix(strings.TrimPrefix(q, prefix), "the ")
		}
	}
	return ""
}

// Candidates are in foreground Z order, excluding OpenDive and hidden windows.
func chooseApp(ref, current string, apps []appChoice, ds []display) (string, error) {
	var match string
	left, right := strings.HasSuffix(ref, " on my left"), strings.HasSuffix(ref, " on my right")
	ref = strings.TrimSuffix(strings.TrimSuffix(ref, " on my left"), " on my right")
	for _, a := range apps {
		if ref == "previous app" {
			if a.id != current {
				return a.id, nil
			}
			continue
		}
		name := strings.TrimSuffix(strings.ToLower(a.app), ".exe")
		browser := name == "msedge" || name == "firefox" || name == "chrome" || name == "brave"
		if name != ref && !(ref == "browser" && browser) && !(ref == "edge" && name == "msedge") {
			continue
		}
		extreme := true
		for _, d := range ds {
			if left && d.X < a.display.X || right && d.X > a.display.X {
				extreme = false
			}
		}
		if !extreme {
			continue
		}
		if match != "" {
			return "", clarifyApp
		}
		match = a.id
	}
	if match == "" {
		return "", clarifyApp
	}
	return match, nil
}
