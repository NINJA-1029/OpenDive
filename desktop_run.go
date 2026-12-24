package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

type desktopContext struct{}
type displayContext struct{}
type voiceDesktop struct{}

var activeDisplay = func() (desktopState, error) { return readDesktop() }

func desktopStateFor(g *grantSet) (desktopState, error) {
	if g.follow {
		return activeDisplay()
	}
	return readDesktop()
}

type desktopState struct {
	display display
	focus   string
}

var readDesktop = func() (desktopState, error) { return desktopState{}, needAccess }
var desktopTarget = func(desktopState, Action, bool) (string, Action, error) { return "", Action{}, needAccess }

func desktopDelay(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(350 * time.Millisecond):
		return nil
	}
}

// Only the native island's explicit desktop run enters this loop. UI, MCP and
// provider replies cannot supply an executable target or a permission grant.
func (s *service) runDesktop(ctx context.Context, m islandMessage) (answer string, runErr error) {
	a := &s.activity
	a.mu.Lock()
	if a.running != "" || (s.assistant.status().Active && ctx.Value(voiceDesktop{}) != true) || s.stream.Status().Active || s.hands.running() || s.stopEpoch.Load() != m.Epoch || ctx.Err() != nil {
		a.mu.Unlock()
		return "", errors.New("Stop the current task before starting desktop control.")
	}
	id := secret()[:16]
	ctx, cancel := context.WithCancel(ctx)
	a.running = id
	a.cancel = cancel
	a.jobs = append([]taskStatus{{ID: id, Goal: historyText(m.Goal), Mode: "desktop", Source: "desktop", State: "working", start: time.Now()}}, a.jobs...)
	if len(a.jobs) > 60 {
		a.jobs = a.jobs[:60]
	}
	a.mu.Unlock()
	defer cancel()
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.running == id {
			if runErr != nil {
				a.closedLocked("error", runErr.Error())
			} else {
				a.closedLocked("done", "Desktop task finished")
			}
		}
	}()

	g := s.access.read()
	allowed := func() bool {
		return ctx.Err() == nil && !s.locked.Load() && g.session && g.Input && g.Window && s.access.read() == g && s.access.sends(localQwen(), true) && s.stopEpoch.Load() == m.Epoch && s.safeScreen()
	}
	if !allowed() {
		return "", needAccess
	}
	if ctx.Value(voiceDesktop{}) == true && (!g.follow || !g.Mic) {
		return "", needAccess
	}
	if demo := demoGoal(m.Goal); demo != "" {
		if !g.follow {
			return "", needAccess
		}
		return s.runExample(ctx, g, demo, allowed)
	}
	local, known := localCommand(m.Goal)
	if known && (local.Kind == "help" || local.Kind == "media") {
		return consoleCapabilityHelp(), nil
	}
	// Fixed built-in launches don't depend on the foreground window.
	if known && local.Kind == "open" && routineLocal(local) {
		if err := validate(local, false); err != nil {
			return "", err

		}
		if !allowed() {
			return "", needAccess
		}
		if err := s.raw.act(ctx, "", "drive", local); err != nil {
			return "", err
		}
		return describe(local), nil
	}
	if !known && unsafePrompt(m.Goal, nil) {
		return "", needAccess
	}
	ctx = context.WithValue(ctx, desktopContext{}, true)
	var history []Action
	retryCount := 0
	retry := func() bool {
		if retryCount >= 3 {
			return false
		}
		retryCount++
		return true
	}
	for len(history) < 12 {
		if err := desktopDelay(ctx); err != nil {
			return "", err
		}
		if !allowed() {
			return "", needAccess
		}
		state, err := desktopStateFor(g)
		if err != nil {
			if errors.Is(err, staleDesktop) && retry() {
				continue
			}
			return "", err
		}
		a := local
		if !known {
			frameCtx := context.WithValue(ctx, displayContext{}, state.display)
			frame, err := primaryImage(frameCtx, s, g)
			if err != nil {
				return "", err
			}
			if len(frame) == 0 || !allowed() {
				return "", needAccess
			}
			a, err = s.raw.plan(ctx, localQwen(), m.Goal, frame, history)
			if err != nil {
				return "", err
			}
			if !allowed() {
				return "", needAccess
			}
			if err = validate(a, true); err != nil {
				return "", err
			}
			if a.Kind == "done" {
				return a.Text, nil
			}
			if a.Kind != "wait" {
				fresh, err := primaryImage(frameCtx, s, g)
				if err != nil {
					return "", err
				}
				if changed(frame, fresh) {
					if retry() {
						continue
					}
					return "", errors.New("Desktop changed during planning. Stopped before input.")
				}
				if n := len(history); n >= 2 && history[n-1] == a && history[n-2] == a {
					return "", errors.New("Stopped a repeating desktop action.")
				}
			}
		} else if err = validate(a, false); err != nil {
			return "", err
		}
		if a.Kind != "wait" {
			if !allowed() {
				return "", needAccess
			}
			current, err := desktopStateFor(g)
			if err != nil || state != current {
				if !known && (err == nil || errors.Is(err, staleDesktop)) && retry() {
					continue
				}
				if err != nil {
					return "", err
				}
				return "", staleDesktop
			}
			id, step, err := desktopTarget(state, a, !known)
			if err != nil {
				if !known && errors.Is(err, staleDesktop) && retry() {
					continue
				}
				return "", err
			}
			if !allowed() {
				return "", needAccess
			}
			mode := "drive"
			if isInk(a.Kind) {
				mode = "guide"
			}
			if err = s.raw.act(ctx, id, mode, step); err != nil {
				return "", err
			}
		}
		if known || isInk(a.Kind) {
			return describe(a), nil
		}
		retryCount = 0
		history = append(history, a)
	}
	return "", errors.New("Desktop stopped after 12 steps. Check progress before continuing.")
}

var staleDesktop = errors.New("The active app or display changed. Desktop control stopped.")

func desktopRules() string {
	rules := strings.Replace(visionRules, "You see one window.", "You see one authorized Windows display. Use screen coordinates. Click a visible app to focus it before typing.", 1)
	if os.Getenv("OPENDIVE_ENABLE_CLI") == "1" {
		rules = strings.Replace(rules, "Never run commands, use a terminal, ", "Use a terminal only when the user explicitly requests CLI work. Never ", 1)
	}
	return strings.Replace(rules, "After each action the user decides whether to continue with a new image.", "Actions execute automatically. Inspect the new image after each step and return done as soon as the goal is met.", 1)
}
func desktopBlockedApp(app string) bool {
	switch strings.ToLower(app) {
	case "cmd.exe", "powershell.exe", "pwsh.exe", "windowsterminal.exe", "conhost.exe":
		return os.Getenv("OPENDIVE_ENABLE_CLI") != "1"
	case "regedit.exe", "credentialuibroker.exe", "consent.exe":
		return true
	}
	return false
}
