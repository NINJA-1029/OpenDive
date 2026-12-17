package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	pointerPattern = regexp.MustCompile(`^(click|double click|right click|move)(?: at| to)? (\d{1,4})[ ,]+(\d{1,4})$`)
	dragPattern    = regexp.MustCompile(`^drag (\d{1,4})[ ,]+(\d{1,4}) to (\d{1,4})[ ,]+(\d{1,4})$`)
	scrollPattern  = regexp.MustCompile(`^scroll (up|down)(?: (\d{1,2}))?$`)
	keyPattern     = regexp.MustCompile(`^(?:[a-z0-9=.,/\[\]-]|f(?:[1-9]|1[012])|enter|tab|esc|space|backspace|delete|insert|home|end|pageup|pagedown|left|right|up|down)$`)
	shortcuts      = map[string]string{
		"next tab": "ctrl+tab", "previous tab": "ctrl+shift+tab", "new tab": "ctrl+t", "close tab": "ctrl+w",
		"zoom in": "ctrl+=", "zoom out": "ctrl+-", "reset zoom": "ctrl+0", "select all": "ctrl+a",
		"copy": "ctrl+c", "paste": "ctrl+v", "cut": "ctrl+x", "undo": "ctrl+z", "redo": "ctrl+y",
		"find": "ctrl+f", "save": "ctrl+s", "refresh": "ctrl+r", "go back": "alt+left", "go forward": "alt+right",
		"page down": "pagedown", "page up": "pageup", "press enter": "enter",
	}
)

func number(s string) int { n, _ := strconv.Atoi(s); return n }

// Only an entire recognized phrase bypasses the model. Literal text keeps case and spacing.
func localCommand(raw string) (Action, bool) {
	raw = strings.TrimSpace(raw)
	if a, ok := parseInk(raw); ok {
		return a, true
	}
	s := strings.ToLower(strings.Join(strings.Fields(raw), " "))
	// Desktop speech recognition can append punctuation to a phrase.
	// Never strip punctuation from dictated text or a standalone period key.
	if !strings.HasPrefix(s, "type ") && !strings.HasSuffix(s, " .") && !strings.HasSuffix(s, "+.") {
		s = strings.TrimSuffix(s, ".")
	}
	if strings.HasPrefix(s, "scroll ") {
		for i, word := range strings.Fields("one two three four five six seven eight nine ten eleven twelve") {
			if strings.HasSuffix(s, " "+word) {
				s = strings.TrimSuffix(s, word) + strconv.Itoa(i+1)
				break
			}
		}
	}
	if key, ok := shortcuts[s]; ok {
		return Action{Kind: "press", Key: key}, true
	}
	if len(raw) > 5 && strings.EqualFold(raw[:5], "type ") {
		return Action{Kind: "type", Text: raw[5:]}, true
	}
	if strings.HasPrefix(s, "press ") {
		k := strings.TrimPrefix(s, "press ")
		k = strings.NewReplacer("control", "ctrl", "escape", "esc", "page up", "pageup", "page down", "pagedown", " plus ", "+", " + ", "+", " ", "+").Replace(k)
		return Action{Kind: "press", Key: k}, true
	}
	if strings.HasPrefix(s, "open ") {
		app := strings.TrimPrefix(s, "open ")
		if app == "file explorer" {
			app = "explorer"
		}
		if strings.HasPrefix(app, "https://") {
			app = strings.TrimSpace(raw[5:])
		} else {
			app = strings.TrimPrefix(strings.TrimSuffix(app, " folder"), "the ")
		}
		if validOpenTarget(app) {
			return Action{Kind: "open", Text: app}, true
		}
	}
	switch s {
	case "click center", "click the center", "click in the middle":
		return Action{Kind: "click", X: 500, Y: 500}, true
	case "scroll down a bit", "scroll down a little":
		return Action{Kind: "scroll", Amount: 1}, true
	case "scroll up a bit", "scroll up a little":
		return Action{Kind: "scroll", Amount: -1}, true
	}
	if s == "wait" {
		return Action{Kind: "wait"}, true
	}
	if m := scrollPattern.FindStringSubmatch(s); m != nil {
		n := 3
		if m[2] != "" {
			n = number(m[2])
		}
		if m[1] == "up" {
			n = -n
		}
		return Action{Kind: "scroll", Amount: n}, true
	}
	if m := pointerPattern.FindStringSubmatch(s); m != nil {
		return Action{Kind: strings.TrimSuffix(m[1], " click"), X: number(m[2]), Y: number(m[3])}, true
	}
	if m := dragPattern.FindStringSubmatch(s); m != nil {
		return Action{Kind: "drag", X: number(m[1]), Y: number(m[2]), X2: number(m[3]), Y2: number(m[4])}, true
	}
	return Action{}, false
}

func validKey(k string) bool {
	parts := strings.Split(k, "+")
	if len(parts) > 4 || !keyPattern.MatchString(parts[len(parts)-1]) {
		return false
	}
	seen := map[string]bool{}
	for _, v := range parts[:len(parts)-1] {
		if seen[v] || (v != "ctrl" && v != "shift" && v != "alt") {
			return false
		}
		seen[v] = true
	}
	return true
}

func validate(a Action, model bool) error {
	bad := errors.New("unsupported or unsafe step. Check the command and try again")
	inRange := func(n int) bool { return n >= 0 && n <= 1000 }
	switch a.Kind {
	case "done":
		if !model || strings.TrimSpace(a.Text) == "" || len(a.Text) > 10000 {
			return bad
		}
	case "wait":
	case "open":
		if model {
			return bad
		}
		if !validOpenTarget(a.Text) {
			return bad
		}
	case "type":
		if a.Text == "" || utf8.RuneCountInString(a.Text) > 1000 || strings.IndexFunc(a.Text, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d'
		}) >= 0 {
			return errors.New("type one line of up to 1,000 characters without control characters")
		}
	case "press":
		if !validKey(a.Key) {
			return errors.New("use a key like enter, ctrl+s or ctrl+shift+t")
		}
		parts := strings.Split(a.Key, "+")
		key := parts[len(parts)-1]
		alt, ctrl, shift := strings.Contains(a.Key, "alt+"), strings.Contains(a.Key, "ctrl+"), strings.Contains(a.Key, "shift+")
		if ctrl && alt && (key == "space" || key == "v") {
			return bad
		}
		if model && ((alt && (key == "tab" || key == "space" || key == "f4")) ||
			((alt || ctrl) && key == "esc") || (key == "delete" && (shift || ctrl && alt))) {
			return bad
		}
	case "scroll":
		if !inRange(a.X) || !inRange(a.Y) {
			return bad
		}
		if a.Amount == 0 || a.Amount < -12 || a.Amount > 12 {
			return errors.New("choose a scroll distance between 1 and 12")
		}
	case "point", "circle", "arrow", "highlight":
		if !inRange(a.X) || !inRange(a.Y) || !inRange(a.X2) || !inRange(a.Y2) || utf8.RuneCountInString(a.Text) > 150 || strings.IndexFunc(a.Text, unicode.IsControl) >= 0 {
			return bad
		}
		if a.Kind == "circle" && (a.Amount < 1 || a.Amount > 500) {
			return bad
		}
		if (a.Kind == "highlight" && (a.X == a.X2 || a.Y == a.Y2)) || (a.Kind == "arrow" && a.X == a.X2 && a.Y == a.Y2) {
			return bad
		}
	case "click", "double", "right", "move", "drag":
		if !inRange(a.X) || !inRange(a.Y) || !inRange(a.X2) || !inRange(a.Y2) {
			return errors.New("coordinates must be between 0 and 1000")
		}
	default:
		return bad
	}
	return nil
}

func describe(a Action) string {
	if isInk(a.Kind) {
		return inkDescription(a)
	}
	switch a.Kind {
	case "open":
		return "Open " + a.Text
	case "press":
		return "Press " + strings.ToUpper(a.Key)
	case "type":
		return "Type " + strconv.Quote(a.Text)
	case "scroll":
		if a.Amount < 0 {
			return fmt.Sprintf("Scroll up %d notches", -a.Amount)
		}
		return fmt.Sprintf("Scroll down %d notches", a.Amount)
	case "wait":
		return "Wait one second"
	case "done":
		return a.Text
	}
	name := map[string]string{"click": "Click", "double": "Double-click", "right": "Right-click", "move": "Move pointer", "drag": "Drag"}[a.Kind]
	label := fmt.Sprintf("%s at %.1f%% across, %.1f%% down", name, float64(a.X)/10, float64(a.Y)/10)
	if a.Kind == "drag" {
		label += fmt.Sprintf(" to %.1f%% across, %.1f%% down", float64(a.X2)/10, float64(a.Y2)/10)
	}
	return label
}
