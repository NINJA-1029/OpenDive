package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

func displayForRect(ds []display, x, y, w, h int) (display, bool) {
	var best display
	area := 0
	for _, d := range ds {
		dx := min(x+w, d.X+d.W) - max(x, d.X)
		dy := min(y+h, d.Y+d.H) - max(y, d.Y)
		if dx > 0 && dy > 0 && dx*dy > area {
			area = dx * dy
			best = d
		}
	}
	return best, area > 0
}

// Only an explicit addressed request on the island can enter automatic
// desktop mode. Plain voice questions never authorize input.
func desktopPhrase(raw string) (string, bool) {
	text, ok := wakeCommand(raw)
	if !ok {
		return "", false
	}
	const prefix = "desktop task "
	if !strings.HasPrefix(strings.ToLower(text), prefix) {
		return "", false
	}
	return strings.TrimSpace(text[len(prefix):]), true
}

func (s *service) spokenDesktop(ctx context.Context, goal string) string {
	g := s.access.read()
	if !g.follow || !g.session || !g.Mic || !g.Input || !g.Window || !s.access.sends(localQwen(), true) {
		return "Enable Voice and all displays with local Qwen in island settings."
	}
	if goal == "" || privateText(goal) || unsafePrompt(goal, nil) {
		return "Please give a short non-private desktop task."
	}
	answer, err := s.runDesktop(context.WithValue(ctx, voiceDesktop{}, true), islandMessage{Epoch: s.stopEpoch.Load(), Goal: goal})
	if err != nil {
		if errors.Is(err, reviewStep) {
			return reviewStep.Error()
		}
		if errors.Is(err, clarifyApp) {
			return clarifyApp.Error()
		}
		return "Desktop task stopped. Check the active app before continuing."
	}
	return answer
}

type demoPair struct {
	owner         *grantSet
	browser, note string
	expires       time.Time
	swapped       bool
}

func demoGoal(goal string) string {
	switch normalizedSpeech(goal) {
	case "run the example domain demo", "run the browser and notepad demo", "open example com and put its title in notepad", "open example com and put its title in notepad side by side":
		return "start"
	case "swap the demo windows", "swap the two demo windows", "swap demo windows":
		return "swap"
	}
	return ""
}

var openExample = func(context.Context, func() bool) (demoPair, error) { return demoPair{}, needAccess }
var placeExample = func(context.Context, demoPair, func() bool) (demoPair, error) { return demoPair{}, needAccess }

// The activity lock's running slot serializes these operations. A correction
// can only move the same two verified windows under the original grant.
func (s *service) runExample(ctx context.Context, g *grantSet, op string, allowed func() bool) (string, error) {
	if !allowed() {
		return "", needAccess
	}
	s.activity.mu.Lock()
	pair := s.example
	s.activity.mu.Unlock()
	if op == "start" {
		var err error
		pair, err = openExample(ctx, allowed)
		if err != nil {
			return "", err
		}
		pair.owner = g
		pair.expires = time.Now().Add(5 * time.Minute)
	} else {
		if pair.owner != g || time.Now().After(pair.expires) {
			return "", errors.New("Start the browser and Notepad demo first.")
		}
		pair.swapped = !pair.swapped
	}
	if !allowed() {
		return "", needAccess
	}
	updated, err := placeExample(ctx, pair, allowed)
	if err != nil || !allowed() {
		return "", staleDesktop
	}
	s.activity.mu.Lock()
	if ctx.Err() == nil {
		s.example = updated
	}
	s.activity.mu.Unlock()
	if op == "swap" {
		return "Swapped the two demo windows.", nil
	}
	return "Opened Example Domain and its title in Notepad, side by side.", nil
}
