package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The continuous session owns its own microphone, turn and playback. No browser
// timer, screenshot, review ticket or MCP capability enters this path.
type companion struct {
	mu      sync.Mutex
	current *conversation
	state   voiceStatus
}

type voiceStatus struct {
	Active bool   `json:"active"`
	Phase  string `json:"phase"`
	Reply  string `json:"reply"`
	Vendor string `json:"vendor,omitempty"`
}

func (c *companion) status() voiceStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Signal immediately, even from the island's message loop. The HTTP caller
// can wait for the same session to release its microphone and playback worker.
func (c *companion) stop() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current == nil {
		c.state = voiceStatus{}
		return nil
	}
	c.current.cancel()
	c.state.Phase, c.state.Reply = "Stopping", ""
	return c.current.done
}
func (c *companion) update(v *conversation, phase, reply string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != v || v.ctx.Err() != nil {
		return
	}
	c.state.Phase, c.state.Reply = phase, reply
}

type voiceEvent struct {
	problem    *providerProblem
	focus      voiceFocus
	kind, text string
	turn       uint64
}

// Bind input to the native window and control present at speech onset.
// No window title, screenshot or field contents enter the conversation.
type voiceFocus struct {
	window, thread, control uintptr
	pid                     uint32
	processBorn             uint64
}

func (f voiceFocus) matches(next voiceFocus) bool {
	return f.window != 0 && f.thread != 0 && f.pid != 0 && f.control != 0 && f.processBorn != 0 && f == next
}

var supportedEditor = func(voiceFocus) bool { return false }

type localDraft struct {
	target  voiceFocus
	phrases []string
}

func (d *localDraft) edit(raw, key string) string {
	phrase := strings.TrimSpace(raw)
	command := normalizedSpeech(phrase)
	lower := strings.ToLower(phrase)
	replace := false
	switch {
	case command == "scratch that":
		if len(d.phrases) > 0 {
			d.phrases = d.phrases[:len(d.phrases)-1]
		}
		return "Last phrase removed."
	case strings.HasPrefix(lower, "literal "):
		phrase = strings.TrimSpace(phrase[len("literal "):])
	case strings.HasPrefix(lower, "replace last phrase with ") || strings.HasPrefix(lower, "replace the last phrase with "):
		replace = true
		if len(d.phrases) == 0 {
			return "Nothing to replace."
		}
		phrase = strings.TrimSpace(phrase[strings.Index(lower, " with ")+6:])
	default:
		if mark, ok := map[string]string{"comma": ",", "period": ".", "full stop": ".", "question mark": "?", "exclamation mark": "!", "new paragraph": "\r\r"}[command]; ok {
			phrase = mark
		}
	}
	n := len(d.phrases)
	if replace {
		n--
	}
	before := strings.Join(d.phrases[:n], "")
	if phrase == "" || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "Try another phrase."
	}
	if before != "" && !strings.HasSuffix(before, "\r") && !strings.ContainsAny(phrase[:1], ",.!?\r") {
		phrase = " " + phrase
	}
	if privateTurn(key, "", strings.ReplaceAll(before+phrase, "\r", " ")) {
		return "Skipped a private or oversized phrase."
	}
	d.phrases = append(d.phrases[:n], phrase)
	return "Draft updated."
}

type conversation struct {
	canDraft    func(voiceFocus) bool
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	events      chan voiceEvent
	focus       func() voiceFocus
	act         func(context.Context, Action, voiceFocus) error
	replyMode   string
	providerKey string
	answer      func(context.Context, string, string) (string, error)
	say         func(context.Context, string) error
	publish     func(string, string)
	settle      time.Duration
}

func (v *conversation) send(e voiceEvent) {
	// Snapshot at the recognition callback, before queueing. The loop can
	// still be processing another event when the foreground app changes.
	if v.focus != nil && (e.kind == "start" || e.kind == "partial" || e.kind == "final") {
		e.focus = v.focus()
	}
	select {
	case v.events <- e:
	case <-v.ctx.Done():
	}
}

func (s *service) startAssistant(r request) error {
	if s.detached.Load() {
		return errors.New("reopen the console first")
	}
	p, err := spokenProvider(r)
	if err != nil {
		return err
	}
	if s.stream.Status().Active || s.hands.running() {
		return errors.New("stop Live sharing and wake-word dictation first")
	}
	s.activity.mu.Lock()
	defer s.activity.mu.Unlock()
	if s.activity.running != "" {
		return errors.New("finish the pending review first")
	}
	c := &s.assistant
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil {
		return errors.New("voice is already running")
	}
	if s.detached.Load() || s.ctx.Err() != nil {
		return errors.New("reopen the console first")
	}
	s.audio.halt()
	ctx, cancel := context.WithCancel(s.ctx)
	say, playbackDone := newPlayback(ctx)
	v := &conversation{
		ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan voiceEvent, 32),
		canDraft: supportedEditor, replyMode: r.Mode, focus: s.island.voiceFocus, act: voiceAction, say: say, settle: 350 * time.Millisecond,
	}
	v.publish = func(phase, reply string) { c.update(v, phase, reply) }
	if p.Vendor != "offline" {
		v.providerKey = p.Key
		v.answer = func(ctx context.Context, q, prior string) (string, error) { return voiceAnswer(ctx, p, q, prior) }
	}
	c.current = v
	c.state = voiceStatus{Active: true, Phase: "Starting", Vendor: p.Vendor}
	go c.run(v, conversationSpeech, playbackDone)
	return nil
}

func (c *companion) run(v *conversation, recognize func(context.Context, func(string, string)) error, playbackDone <-chan struct{}) {
	captureDone := make(chan struct{})
	go func() {
		defer close(captureDone)
		err := recognize(v.ctx, func(kind, text string) { v.send(voiceEvent{kind: kind, text: text}) })
		if v.ctx.Err() == nil {
			msg := "The microphone stopped. Start again to reconnect."
			if err != nil {
				msg = err.Error()
			}
			v.send(voiceEvent{kind: "error", text: msg})
		}
	}()
	problem := v.loop()
	c.stop()
	<-captureDone
	<-playbackDone
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = nil
	c.state = voiceStatus{Reply: problem}
	close(v.done)
}

var privateSpeech = regexp.MustCompile(`(?i)\b(pass[ -]?(word|code|phrase)|pin|otp|access code|recovery (code|phrase)|seed phrase|auth(entication)? code|two factor|routing number|ssn|one[ -]?time|verification|security code|secret|token|api[ _-]?key|bearer|ssh[ -]?key|private|sensitive|credentials?|login|sign in|bank(ing)?|account|card|cvv|payment|pay|transfer|purchase|buy|social security|aadhaar|passport|address|phone|e-?mail|clipboard|medical|health record|salary|tax|messages?|inbox|contacts?|screenshot|screen|files?|documents?|upload|share|send|delete|remove|format disk|terminal|powershell|command prompt)\b|@|https?://|[a-z0-9_-]{24,}|((zero|one|two|three|four|five|six|seven|eight|nine)[ ,-]+){3}(zero|one|two|three|four|five|six|seven|eight|nine)\b`)

// Recognizers can return native-script keywords and decimal digits. Keep this
// a conservative local heuristic; a cue is still required for every question.
var privateTerms = regexp.MustCompile(`(?i)contrase[nñ]a|mot de passe|passwort|senha|पासवर्ड|गुप्त कोड|கடவுச்சொல்|密码|密碼|كلمة المرور|código de (acceso|verificación|seguridad)|tarjeta de crédito|pasaporte|पासकोड|ओटीपी|आधार|खाता|கடவுச் சொல்|கடவுக்குறியீடு|ஓடிபி|ஆதார்`)
var spokenDate = regexp.MustCompile(`(?i)\b(?:[12][0-9]{3}-[0-9]{2}-[0-9]{2}|[a-z]{3,9} [0-9]{1,2},? [12][0-9]{3}|[0-9]{1,2} [a-z]{3,9} [12][0-9]{3})\b`)

// Exempt complete calendar dates only. A bare four-digit value may be a PIN.
func maskCalendarDate(value string) string {
	clean := strings.ReplaceAll(value, ",", "")
	for _, layout := range []string{"2006-01-02", "January 2 2006", "Jan 2 2006", "2 January 2006", "2 Jan 2006"} {
		if _, err := time.Parse(layout, clean); err == nil {
			return "date"
		}
	}
	return value
}

var speechDigits = regexp.MustCompile(`(\p{Nd}[ .-]*){4}`)

func privateText(s string) bool {
	if len(s) > 2400 || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return true
	}
	if privateTerms.MatchString(s) || privateSpeech.MatchString(s) {
		return true
	}
	normalized := normalizedSpeech(s)
	if privateSpeech.MatchString(normalized) {
		return true
	}
	if !speechDigits.MatchString(normalized) {
		return false
	}
	masked := spokenDate.ReplaceAllStringFunc(s, maskCalendarDate)
	return masked == s || speechDigits.MatchString(normalizedSpeech(masked))
}

// Check both fragments independently and across their boundary. Removing
// the repeated cue here is for screening only, never for authorising a turn.
func privateTurn(key, prior, raw string) bool {
	if privateText(raw) || privateText(prior) {
		return true
	}
	if key != "" && (strings.Contains(raw, key) || strings.Contains(prior, key)) {
		return true
	}
	if prior == "" || raw == "" {
		return false
	}
	if q, ok := wakeCommand(raw); ok {
		raw = q
	}
	if key != "" && (strings.Contains(prior+raw, key) || strings.Contains(raw+prior, key)) {
		return true
	}
	return privateText(prior + " " + raw)
}

func normalizedSpeech(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}
func voiceIntent(raw string) (Action, string, bool) {
	text := strings.TrimSpace(raw)
	if cmd, ok := wakeCommand(text); ok {
		text = cmd
	}
	for _, prefix := range []string{"please ", "can you ", "could you ", "please "} {
		if strings.HasPrefix(strings.ToLower(text), prefix) {
			text = strings.TrimSpace(text[len(prefix):])
		}
	}
	switch normalizedSpeech(text) {
	case "launch notepad", "start notepad", "open note pad":
		text = "open notepad"
	case "launch calculator", "start calculator", "open the calculator app":
		text = "open calculator"
	case "launch paint", "start paint":
		text = "open paint"
	case "open a new tab", "open new tab":
		text = "new tab"
	case "go to the next tab", "switch to the next tab":
		text = "next tab"
	case "go to the previous tab", "switch to the previous tab":
		text = "previous tab"
	case "turn it up", "volume up", "turn up the volume", "louder":
		return Action{Kind: "media", Key: "louder"}, "Volume up.", true
	case "turn it down", "volume down", "turn down the volume", "quieter":
		return Action{Kind: "media", Key: "quieter"}, "Volume down.", true
	case "play pause", "pause music", "resume music", "toggle playback":
		return Action{Kind: "media", Key: "toggle"}, "Done.", true
	case "next track", "next song":
		return Action{Kind: "media", Key: "next"}, "Done.", true
	case "previous track", "previous song":
		return Action{Kind: "media", Key: "back"}, "Done.", true
	case "time", "what time is it", "what is the time", "tell me the time":
		return Action{}, time.Now().Format("It's 3:04 PM."), true
	case "date", "what day is it", "what is the date", "what s the date", "today s date":
		return Action{}, time.Now().Format("Today is Monday, January 2."), true
	case "hello", "hi", "hey", "hello opendive":
		return Action{}, "I'm listening. How can I help?", true
	case "help", "what can you do":
		return Action{}, "Try opening Calculator or scrolling down. Say OpenDive before a question. Say stop listening to end the session.", true
	}
	if !strings.HasPrefix(strings.ToLower(text), "type ") {
		text = strings.TrimRight(text, "!?")
	}
	a, known := localCommand(text)
	if !known {
		return Action{}, "", false
	}
	if validate(a, false) == nil {
		switch a.Kind {
		case "open":
			switch a.Text {
			case "notepad", "calculator", "paint", "clock":
				return a, "Opened " + a.Text + ".", true
			}
		case "scroll":
			return a, "Done.", true
		case "type":
			return a, "Typed in Notepad.", true
		case "press":
			switch a.Key {
			case "ctrl+tab", "ctrl+shift+tab", "ctrl+t", "ctrl+=", "ctrl+-", "ctrl+0", "pagedown", "pageup":
				return a, "Done.", true
			}
		}
	}
	return Action{}, "That step needs the console.", true
}

const modelErrorReply = "I couldn't get a reply. Check your model settings."
const privacyReply = "I skipped that for privacy."

// A cue is valid for a single recognition result. Never treat ambient speech
// as a follow-up just because an earlier turn was addressed to the model.
func modelQuestion(raw string) string {
	q, addressed := wakeCommand(raw)
	if !addressed || privateText(raw) {
		return ""
	}
	if _, _, local := voiceIntent(raw); local {
		return ""
	}
	return q
}

func (v *conversation) respond(ctx context.Context, q, prior string, focus voiceFocus) string {
	return v.respondTurn(ctx, q, prior, focus, &voiceEvent{}, time.Time{})
}
func (v *conversation) respondTurn(ctx context.Context, q, prior string, focus voiceFocus, event *voiceEvent, blockedUntil time.Time) string {
	if privateTurn(v.providerKey, prior, q) {
		return privacyReply
	}
	a, reply, known := voiceIntent(q)
	if known {
		if a.Kind != "" {
			if ctx.Err() != nil {
				return ""
			}
			if _, addressed := wakeCommand(q); a.Kind == "type" && !addressed {
				return "Say OpenDive before typing."
			}
			if a.Kind != "open" && a.Kind != "media" && (v.focus == nil || !focus.matches(v.focus())) {
				return "I canceled that because focus changed or couldn't be verified."
			}
			if err := v.act(ctx, a, focus); err != nil {
				return "I couldn't do that here. Check the active app."
			}
		}
		return reply
	}
	q = modelQuestion(q)
	if q == "" || ctx.Err() != nil {
		return ""
	}
	if v.answer == nil {
		return "I can run local commands. For questions, connect a model in Settings."
	}
	if time.Now().Before(blockedUntil) {
		event.problem = &providerProblem{message: "Provider busy. Local commands still work.", retry: true, after: blockedUntil}
		return event.problem.message
	}
	answer, err := v.answer(ctx, q, prior)
	if err != nil {
		event.problem = classifyProblem(err)
		return event.problem.message
	}
	if privateTurn(v.providerKey, q, answer) {
		return privacyReply
	}
	return answer
}

// Leave room for a continuation hint. With no sentence boundary, fall
// back to a word or rune boundary without dropping any of the remaining text.
func replySegment(text string, short bool) (string, string) {
	runes := []rune(strings.TrimSpace(text))
	limit := 450
	if short {
		limit = 150
	}
	end, word := 0, 0
	for i, r := range runes[:min(limit, len(runes))] {
		if unicode.IsSpace(r) {
			word = i
		}
		if strings.ContainsRune(".?!。！？", r) {
			end = i + 1
			if short {
				break
			}
		}
	}
	if len(runes) <= limit && (!short || end == 0) {
		return string(runes), ""
	}
	if end == 0 {
		end = word
	}
	if end == 0 {
		end = min(limit, len(runes))
	}
	return strings.TrimSpace(string(runes[:end])), strings.TrimSpace(string(runes[end:]))
}

// Only this loop changes the active turn. Cancellation stops the underlying
// process/request and the sequence check discards late completions as well.
func (v *conversation) loop() string {
	var seq uint64
	var focus voiceFocus

	var interrupt context.CancelFunc
	var pending, current, prior, echo, phase string
	var echoUntil time.Time
	var expiry <-chan time.Time
	remember := func(text string) {
		prior, expiry = "", nil
		if text != "" && !privateTurn(v.providerKey, "", text) {
			prior = briefContext(text)
			expiry = time.After(45 * time.Second)
		}
	}
	var timer *time.Timer
	var deadline <-chan time.Time
	disarm := func() {
		if timer != nil {
			timer.Stop()
		}
		deadline = nil
	}
	arm := func(d time.Duration) { disarm(); timer = time.NewTimer(d); deadline = timer.C }
	cancel := func() {
		seq++
		if interrupt != nil {
			interrupt()
			interrupt = nil
		}
		disarm()
	}
	defer cancel()
	set := func(state, text string) { phase = state; v.publish(state, text) }
	var blockedUntil time.Time
	var retryQuestion, retryContext string
	var retryExpires time.Time
	clearRetry := func() { retryQuestion, retryContext = "", ""; retryExpires = time.Time{} }
	var draft *localDraft
	dropDraftResult := false
	var watchFocus <-chan time.Time
	mode := v.replyMode
	var full, segment, remaining string
	var clearReply <-chan time.Time
	forgetReply := func() { full, segment, remaining, echo = "", "", "", ""; clearReply = nil }
	play := func() {
		cancel()
		pending, current = "", ""
		focus = voiceFocus{}
		text, caption := segment, full
		if remaining != "" {
			text += " More available. Say continue."
			caption += " · More available. Say continue."
		}
		if mode == "captions" {
			set("Listening", full)
			return
		}
		echo = normalizedSpeech(text)
		set("Speaking", caption)
		ctx, stop := context.WithCancel(v.ctx)
		interrupt = stop
		go func(n uint64) {
			defer stop()
			if err := v.say(ctx, text); err != nil {
				caption = "Playback unavailable. " + caption
			}
			v.send(voiceEvent{kind: "spoken", text: caption, turn: n})
		}(seq)
	}
	listen := func() {
		if phase == "Speaking" {
			echoUntil = time.Now().Add(900 * time.Millisecond)
		}
		if phase == "Thinking" && v.answer != nil {
			if question := modelQuestion(current); question != "" {
				remember(strings.TrimSpace(prior + " " + question))
			}
		}
		current = ""
		cancel()
		set("Hearing", "")
		arm(15 * time.Second)
	}
	for {
		select {
		case <-v.ctx.Done():
			return ""
		case <-watchFocus:
			if draft != nil {
				if !draft.target.matches(v.focus()) {
					dropDraftResult = true
					draft = nil
					watchFocus = nil
					focus = voiceFocus{}
					set("Listening", "Draft discarded because focus changed.")
				} else {
					watchFocus = time.After(100 * time.Millisecond)
				}
			}
		case <-clearReply:
			clearRetry()
			forgetReply()
			if phase == "Speaking" || phase == "Listening" {
				cancel()
				set("Listening", "")
			}
		case <-expiry:
			remember("")
		case <-deadline:
			target := focus
			focus = voiceFocus{}
			disarm()
			if phase == "Hearing" || pending == "" {
				pending = ""
				set("Listening", "")
				continue
			}
			cancel()
			forgetReply()
			current, pending = pending, ""
			if privateTurn(v.providerKey, prior, current) {
				remember("")
				current, echo = "private", ""
			}
			set("Thinking", "")
			ctx, stop := context.WithTimeout(v.ctx, 45*time.Second)
			interrupt = stop
			go func(n uint64, q, contextText string, target voiceFocus, until time.Time) {
				defer stop()
				event := voiceEvent{kind: "answer", turn: n}
				event.text = v.respondTurn(ctx, q, contextText, target, &event, until)
				v.send(event)
			}(seq, current, prior, target, blockedUntil)
		case e := <-v.events:
			if v.ctx.Err() != nil {
				return ""
			}
			switch e.kind {
			case "ready":
				set("Listening", "")
			case "error":
				return e.text
			case "start", "partial", "final", "empty":
				// A late result from a discarded editor must never become a model question.
				if dropDraftResult {
					if e.kind == "start" {
						dropDraftResult = false
					} else {
						if e.kind == "final" || e.kind == "empty" {
							dropDraftResult = false
						}
						if e.kind == "final" && normalizedSpeech(e.text) == "stop listening" {
							return ""
						}
						continue
					}
				}
				// A partial or final cannot establish a target. Once a change
				// is observed, even a switch back invalidates the whole turn.
				if e.kind == "start" && pending == "" && phase != "Hearing" {
					focus = e.focus
				} else if !focus.matches(e.focus) {
					focus = voiceFocus{}
				}
				// During playback wait for the first non-echo hypothesis. A headset
				// remains preferable on machines without acoustic echo cancellation.
				if draft != nil && e.kind != "final" {
					if e.kind == "empty" {
						focus = voiceFocus{}
					}
					if e.kind != "empty" && !draft.target.matches(e.focus) {
						dropDraftResult = true
						draft = nil
						watchFocus = nil
						focus = voiceFocus{}
						set("Listening", "Draft discarded because focus changed.")
					}
					continue
				}
				if e.kind == "start" {
					if phase != "Speaking" {
						listen()
					}
					continue
				}
				words := normalizedSpeech(e.text)
				echoed := words != "quiet" && words != "continue" && words != "repeat" && words != "stop" && words != "stop listening" && words != "cancel" && words != "forget that" && words != "stop talking" &&
					(phase == "Speaking" || time.Now().Before(echoUntil)) && strings.Contains(" "+echo+" ", " "+words+" ")
				if e.kind == "empty" || words == "" || echoed {
					if e.kind != "partial" {
						focus = voiceFocus{}
						if phase == "Hearing" {
							pending = ""
							disarm()
							set("Listening", "")
						}
					}
					continue
				}
				if e.kind == "partial" {
					if phase != "Hearing" {
						listen()
					}
					continue
				}
				cmd := e.text
				if rest, ok := wakeCommand(cmd); ok {
					cmd = rest
				}
				command := normalizedSpeech(cmd)
				if draft == nil && command == "retry" {
					cancel()
					focus = voiceFocus{}
					pending, current = "", ""
					if retryQuestion == "" || !time.Now().Before(retryExpires) {
						clearRetry()
						set("Listening", "No current question to retry.")
						continue
					}
					if time.Now().Before(blockedUntil) {
						set("Listening", "Provider busy. Wait before retrying.")
						continue
					}
					pending, prior = retryQuestion, retryContext
					clearRetry()
					forgetReply()
					set("Finishing", "")
					arm(0)
					continue
				}
				if command != "repeat" && command != "quiet" && command != "continue" {
					clearRetry()
				}
				if draft != nil {
					d := draft
					valid := d.target.matches(focus) && d.target.matches(v.focus())
					focus = voiceFocus{}
					switch command {
					case "stop listening", "end session", "go to sleep", "turn off microphone":
						return ""
					case "cancel", "discard", "discard draft", "forget that", "stop":
						draft = nil
						watchFocus = nil
						set("Listening", "Draft discarded.")
					case "insert draft":
						draft = nil
						watchFocus = nil
						text := strings.Join(d.phrases, "")
						if !valid || text == "" || !v.canDraft(d.target) {
							set("Listening", "Draft cancelled. Check the editor.")
							continue
						}
						set("Inserting", "")
						ctx, stop := context.WithCancel(v.ctx)
						interrupt = stop
						go func(n uint64) {
							defer stop()
							msg := "Draft inserted."
							if err := v.act(ctx, Action{Kind: "type", Text: text}, d.target); err != nil {
								msg = "Insertion interrupted. Check the document."
							}
							v.send(voiceEvent{kind: "inserted", turn: n, text: msg})
						}(seq)
					default:
						if !valid {
							draft = nil
							watchFocus = nil
							set("Listening", "Draft discarded because focus changed.")
							continue
						}
						set("Drafting", d.edit(e.text, v.providerKey))
					}
					continue
				}
				if _, addressed := wakeCommand(e.text); addressed && command == "start draft" {
					cancel()
					forgetReply()
					remember("")
					pending, current = "", ""
					if v.focus == nil || !focus.matches(v.focus()) || v.canDraft == nil || !v.canDraft(focus) {
						set("Listening", "Focus a Notepad editor and try again.")
					} else {
						draft = &localDraft{target: focus}
						watchFocus = time.After(100 * time.Millisecond)
						set("Drafting", "Local draft. Say insert draft or discard.")
					}
					focus = voiceFocus{}
					continue
				}
				switch command {
				case "stop listening", "go to sleep", "turn off microphone", "end session":
					return ""
				case "repeat", "continue", "speak replies":
					action := normalizedSpeech(cmd)
					if action == "speak replies" {
						mode = "spoken"
					}
					if full == "" || action == "continue" && remaining == "" {
						cancel()
						pending, current = "", ""
						focus = voiceFocus{}
						set("Listening", "")
						continue
					}
					if action == "continue" {
						segment, remaining = replySegment(remaining, mode == "short")
					}
					play()
					continue
				case "quiet":
					mode = "captions"
					cancel()
					pending, current = "", ""
					focus = voiceFocus{}
					set("Listening", full)
					continue
				case "stop talking", "stop speaking", "hold on", "pause":
					// Preserve only addressed context, with its existing expiry.
					if phase == "Thinking" || phase == "Speaking" {
						listen()
					}
					cancel()
					focus = voiceFocus{}
					pending, current = "", ""
					set("Listening", "")
					continue
				case "stop", "cancel", "never mind", "nevermind", "forget that":
					forgetReply()
					cancel()
					focus = voiceFocus{}
					pending, current, echo = "", "", ""
					remember("")
					set("Listening", "")
					continue
				}
				if phase != "Hearing" {
					listen()
				}
				// A second recognition result replaces a cued phrase. Appending
				// uncued fragments could leak a bystander into a model request.
				if privateTurn(v.providerKey, pending, e.text) || privateTurn(v.providerKey, prior, e.text) {
					remember("")
					pending, echo = "private", ""
				} else if pending != "private" {
					_, addressed := wakeCommand(e.text)
					if addressed || wakePrefix.MatchString(pending) {
						pending = strings.TrimSpace(e.text)
					} else if strings.HasPrefix(strings.ToLower(cmd), "actually ") {
						pending = strings.TrimSpace(cmd[len("actually "):])
					} else {
						pending = strings.TrimSpace(pending + " " + cmd)
					}
					if !addressed && wakePrefix.MatchString(pending) {
						pending = ""
					}
					if privateTurn(v.providerKey, prior, pending) {
						remember("")
						pending, echo = "private", ""
					}
				}
				set("Finishing", "")
				arm(v.settle)
			case "inserted":
				if e.turn == seq {
					cancel()
					set("Listening", e.text)
				}
			case "answer":
				if e.turn != seq || phase != "Thinking" {
					continue
				}
				if e.text == "" {
					current = ""
					cancel()
					set("Listening", "")
					continue
				}
				if e.problem != nil {
					if e.problem.after.After(blockedUntil) {
						blockedUntil = e.problem.after
					}
					if e.problem.retry && modelQuestion(current) != "" && time.Until(blockedUntil) < 45*time.Second {
						retryQuestion, retryContext = current, prior
						retryExpires = time.Now().Add(45 * time.Second)
						if time.Now().Before(blockedUntil) {
							e.text += " Say retry in " + time.Until(blockedUntil).Round(time.Second).String() + "."
						} else {
							e.text += " Say retry to try again."
						}
					}
					remember("")
				} else if e.text == privacyReply || e.text == modelErrorReply {
					remember("")
				} else if q := modelQuestion(current); q != "" && v.answer != nil {
					remember(q + " / " + e.text)
				} else {
					remember("")
				}
				current = ""
				cancel()
				full = e.text
				segment, remaining = replySegment(full, mode == "short")
				clearReply = time.After(45 * time.Second)
				play()
			case "spoken":
				if e.turn != seq || phase != "Speaking" {
					continue
				}
				echoUntil = time.Now().Add(1200 * time.Millisecond)
				set("Listening", e.text)
			}
		}
	}
}
