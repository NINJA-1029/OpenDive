package main

import "strings"

// Local phrases and the voice allowlist share one source. Model output passes
// through validate separately and is never looked up here for execution.
type capability struct {
	Example, Targets, Risk, Input, Cancel string
	Voice                                 bool
	kind                                  string
	commands                              map[string]string
}

var commandCapabilities = []capability{
	{Example: "open Calculator", Targets: "Calculator, Notepad, Paint or Clock", Risk: "launch", Input: "app name", Cancel: "cancel before launch", Voice: true, kind: "open",
		commands: map[string]string{"open calculator": "calculator", "open notepad": "notepad", "open paint": "paint", "open clock": "clock"}},
	{Example: "scroll down two", Targets: "browser or Notepad", Risk: "navigation", Input: "direction and optional distance", Cancel: "stops on focus change", Voice: true, kind: "scroll"},
	{Example: "go to top", Targets: "browser", Risk: "navigation", Input: "focused tab", Cancel: "stops on focus change", Voice: true, kind: "press",
		commands: map[string]string{"go to top": "ctrl+home", "go to the top": "ctrl+home", "go to bottom": "ctrl+end", "go to the bottom": "ctrl+end",
			"next tab": "ctrl+tab", "previous tab": "ctrl+shift+tab", "new tab": "ctrl+t", "zoom in": "ctrl+=", "zoom out": "ctrl+-", "reset zoom": "ctrl+0"}},
	{Example: "start of line", Targets: "Notepad", Risk: "navigation", Input: "focused editor", Cancel: "stops on focus change", Voice: true, kind: "press",
		commands: map[string]string{"start of line": "home", "go to start of line": "home", "end of line": "end", "go to end of line": "end"}},
	{Example: "page down", Targets: "browser or Notepad", Risk: "navigation", Input: "focused window", Cancel: "stops on focus change", Voice: true, kind: "press",
		commands: map[string]string{"page up": "pageup", "page down": "pagedown"}},
	{Example: "pause music", Targets: "Windows media", Risk: "playback", Input: "voice only", Cancel: "cancel before dispatch", Voice: true, kind: "media",
		commands: map[string]string{"turn it up": "louder", "volume up": "louder", "turn up the volume": "louder", "louder": "louder",
			"turn it down": "quieter", "volume down": "quieter", "turn down the volume": "quieter", "quieter": "quieter",
			"pause music": "pause", "pause the music": "pause", "pause playback": "pause", "resume music": "play", "resume the music": "play", "resume playback": "play",
			"toggle playback": "toggle", "play pause": "toggle", "next track": "next", "next song": "next", "previous track": "back", "previous song": "back"}},
	{Example: "type hello", Targets: "Notepad", Risk: "text input", Input: "OpenDive cue and focused editor", Cancel: "cancel before each character", Voice: true, kind: "type"},
	{Example: "find", Targets: "selected window", Risk: "review", Input: "console approval", Cancel: "cancel before approval", kind: "press",
		commands: map[string]string{"close tab": "ctrl+w", "select all": "ctrl+a", "copy": "ctrl+c", "paste": "ctrl+v", "cut": "ctrl+x", "undo": "ctrl+z", "redo": "ctrl+y", "find": "ctrl+f", "save": "ctrl+s", "refresh": "ctrl+r", "go back": "alt+left", "go forward": "alt+right", "press enter": "enter"}},
	{Example: "click center", Targets: "selected window", Risk: "review", Input: "console approval", Cancel: "cancel before approval", kind: "click"},
}

func namedCommand(phrase string) (Action, bool) {
	for _, c := range commandCapabilities {
		if value, ok := c.commands[phrase]; ok {
			if c.kind == "open" {
				return Action{Kind: c.kind, Text: value}, true
			}
			return Action{Kind: c.kind, Key: value}, true
		}
	}
	return Action{}, false
}

func voiceCapability(a Action) (string, bool) {
	const review = "Use the console to review the target and approve that step."
	if a.Kind != "media" && validate(a, false) != nil {
		return review, false
	}
	for _, c := range commandCapabilities {
		if !c.Voice || c.kind != a.Kind {
			continue
		}
		switch a.Kind {
		case "type":
			return "Typed in Notepad.", true
		case "scroll":
			return "Done.", true
		}
		for _, value := range c.commands {
			if a.Kind == "open" {
				if value == a.Text {
					return "Opened " + a.Text + ".", true
				}
			} else if value == a.Key {
				if value == "louder" {
					return "Volume up.", true
				}
				if value == "quieter" {
					return "Volume down.", true
				}
				return "Done.", true
			}
		}
	}
	return review, false
}

func voiceCapabilityHelp() string {
	var examples []string
	for _, c := range commandCapabilities {
		if c.Voice && c.kind != "type" {
			examples = append(examples, c.Example)
		}
	}
	return "Try " + strings.Join(examples, ", ") + ". Say Lilly or OpenDive before typing or asking a question. Say stop listening to end the session."
}

func consoleCapabilityHelp() string {
	lines := []string{"Say “stop listening” or press Esc to stop. Use the console for reviewed actions."}
	for _, c := range commandCapabilities {
		lines = append(lines, c.Example+" · "+c.Targets+" · "+c.Input+" · "+c.Risk+" · "+c.Cancel)
	}
	return strings.Join(lines, "\n")
}
