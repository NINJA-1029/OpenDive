package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

type speedKey struct{}

func pacing(speed string, fast, balanced, deliberate int) time.Duration {
	ms := balanced
	switch speed {
	case "fast":
		ms = fast
	case "deliberate":
		ms = deliberate
	}
	return time.Duration(ms) * time.Millisecond
}

var (
	edgeInk   = regexp.MustCompile(`(?i)^(arrow|highlight) +(\d{1,4}) +(\d{1,4}) +(\d{1,4}) +(\d{1,4})$`)
	circleInk = regexp.MustCompile(`(?i)^circle +(\d{1,4}) +(\d{1,4}) +(\d{1,4})$`)
	pointInk  = regexp.MustCompile(`(?i)^point +(\d{1,4}) +(\d{1,4})(?: +(.+))?$`)
)

func isInk(k string) bool { return k == "circle" || k == "highlight" || k == "point" || k == "arrow" }
func parseInk(raw string) (Action, bool) {
	if m := edgeInk.FindStringSubmatch(raw); m != nil {
		return Action{Kind: strings.ToLower(m[1]), X: number(m[2]), Y: number(m[3]), X2: number(m[4]), Y2: number(m[5])}, true
	}
	if m := circleInk.FindStringSubmatch(raw); m != nil {
		return Action{Kind: "circle", X: number(m[1]), Y: number(m[2]), Amount: number(m[3])}, true
	}
	if m := pointInk.FindStringSubmatch(raw); m != nil {
		return Action{Kind: "point", X: number(m[1]), Y: number(m[2]), Text: m[3]}, true
	}
	return Action{}, false
}
func inkDescription(a Action) string {
	switch a.Kind {
	case "point":
		return strings.TrimSpace(fmt.Sprintf("Point at (%d, %d) %s", a.X, a.Y, a.Text))
	case "circle":
		return fmt.Sprintf("Circle (%d, %d) with radius %d", a.X, a.Y, a.Amount)
	}
	return fmt.Sprintf("Draw %s from (%d, %d) to (%d, %d)", a.Kind, a.X, a.Y, a.X2, a.Y2)
}
