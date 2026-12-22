package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var nextClause = regexp.MustCompile("(?i),? (?:and )?then ")
var reviewStep = errors.New("Review this action in the console before it runs.")

// Compile the entire sequence before making any change. Dictated text is
// terminal so a phrase inside a note cannot start a second command.
func localSteps(goal string) ([]Action, error) {
	if strings.HasPrefix(strings.ToLower(goal), "type ") {
		return nil, nil
	}
	parts := nextClause.Split(goal, 13)
	if len(parts) < 2 {
		return nil, nil
	}
	if len(parts) > 12 {
		return nil, reviewStep
	}
	var steps []Action
	for i, p := range parts {
		a, ok := localCommand(p)
		if ref := switchReference(p); ref != "" {
			a = Action{Kind: "switch", Text: ref}
		} else {
			_, safe := voiceCapability(a)
			if !ok || !safe || a.Kind == "media" || a.Kind == "open" && a.Text != "notepad" || a.Kind == "type" && (i != len(parts)-1 || privateText(a.Text)) {
				return nil, reviewStep
			}
		}
		steps = append(steps, a)
	}
	return steps, nil
}

func (s *service) runSteps(ctx context.Context, g *grantSet, steps []Action, allowed func() bool) (string, error) {
	if !g.follow {
		return "", needAccess
	}
	var previous desktopState
	for i, a := range steps {
		if !allowed() {
			return "", needAccess
		}
		state, err := activeDisplay()
		if err != nil || i > 0 && previous != state {
			return "", fmt.Errorf("After %d steps: %w", i, staleDesktop)
		}
		if a.Kind == "switch" {
			err = switchApp(ctx, state, a.Text, allowed)
		} else {
			if a.Kind == "type" && !strings.EqualFold(state.app, "notepad.exe") {
				return "", reviewStep
			}
			var id string
			var action Action
			id, action, err = desktopTarget(state, a, false)
			if err == nil {
				current, e := activeDisplay()
				if e != nil || state != current || !allowed() {
					return "", staleDesktop
				}
				err = s.raw.act(context.WithValue(ctx, desktopBinding{}, state), id, "drive", action)
			}
		}
		if err != nil {
			return "", fmt.Errorf("Stopped after %d steps: %w", i, err)
		}
		if !allowed() {
			return "", needAccess
		}
		previous, err = afterStep(ctx, state, a, allowed)
		if err != nil {
			return "", fmt.Errorf("Sent step %d but could not verify it: %w", i+1, err)
		}
	}
	return fmt.Sprintf("Ran %d steps.", len(steps)), nil
}

func afterStep(ctx context.Context, state desktopState, a Action, allowed func() bool) (desktopState, error) {
	now, e := activeDisplay()
	if e != nil || !allowed() || a.Kind == "open" && (!strings.EqualFold(now.app, "notepad.exe") || now.focus == state.focus) || a.Kind != "open" && a.Kind != "switch" && now.focus != state.focus {
		return now, staleDesktop
	}
	return now, nil
}

// A page cannot supply authorization to type, submit, or click. For an
// unfamiliar target, a point is a suggestion and carries no button input.
func plannerStep(goal string, a Action) (Action, error) {
	switch a.Kind {
	case "done", "wait", "move", "point", "highlight", "arrow", "circle":
		return a, nil
	case "click":
		if strings.HasPrefix(normalizedSpeech(goal), "find ") {
			return Action{Kind: "move", X: a.X, Y: a.Y}, nil
		}
	case "scroll":
		if strings.HasPrefix(normalizedSpeech(goal), "look for ") {
			return a, nil
		}
	}
	return Action{}, reviewStep
}
