package main

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The continuous session owns its own microphone, turn and playback. No browser
// timer, screenshot, review ticket or MCP capability enters this path.
type companion struct {
	peak    uint8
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

type longPauseKey struct{}

type conversation struct {
	screen      func(context.Context, string) string
	desktop     func(context.Context, string) string
	requireWake bool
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
	return s.startVoice(r, false)
}

func (s *service) startVoice(r request, tray bool) error {
	if (!tray && s.detached.Load()) || s.locked.Load() {
		return errors.New("reopen the console first")
	}
	if !s.access.read().Mic {
		return needAccess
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
	if (!tray && s.detached.Load()) || s.locked.Load() || s.ctx.Err() != nil {
		return errors.New("reopen the console first")
	}
	if s.barCancel != nil {
		s.barCancel()
		s.barCancel = nil
	}
	s.audio.halt()
	ctx, cancel := context.WithCancel(context.WithValue(s.ctx, longPauseKey{}, r.LongPause))
	say, playbackDone := newPlayback(ctx)
	v := &conversation{
		ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan voiceEvent, 32),
		screen: s.localScreen, requireWake: r.RequireWake, canDraft: supportedEditor, replyMode: r.Mode, focus: s.island.voiceFocus, act: s.permittedInput, say: say, settle: 350 * time.Millisecond,
	}
	if tray {
		v.desktop = s.spokenDesktop
	}
	v.publish = func(phase, reply string) { c.update(v, phase, reply) }
	if p.Vendor != "offline" {
		if !s.access.sends(p, false) {
			cancel()
			return needAccess
		}
		v.providerKey = p.Key
		v.answer = func(ctx context.Context, q, prior string) (string, error) {
			if !s.access.sends(p, false) {
				return "", needAccess
			}
			return voiceAnswer(ctx, p, q, prior)
		}
	}
	s.resumeHint.Store(false)
	c.current = v
	c.peak = 0
	c.state = voiceStatus{Active: true, Phase: "Starting", Vendor: p.Vendor}
	s.wakeMonitor()
	recognize := conversationSpeech
	if tray && bundledWhisper == "yes" {
		recognize = islandSpeech
	}
	go c.run(v, recognize, playbackDone)
	return nil
}

func (c *companion) takePeak() uint8 {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.peak
	c.peak = 0
	return p
}

func (c *companion) run(v *conversation, recognize func(context.Context, func(string, string)) error, playbackDone <-chan struct{}) {
	captureDone := make(chan struct{})
	go func() {
		defer close(captureDone)
		err := recognize(v.ctx, func(kind, text string) {
			if kind == "level" {
				if n, err := strconv.ParseUint(text, 10, 8); err == nil && n <= 100 {
					c.mu.Lock()
					if c.current == v {
						c.peak = max(c.peak, uint8(n))
					}
					c.mu.Unlock()
				}
				return
			}
			v.send(voiceEvent{kind: kind, text: text})
		})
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
	case "time", "what time is it", "what is the time", "tell me the time":
		return Action{}, time.Now().Format("It's 3:04 PM."), true
	case "date", "what day is it", "what is the date", "what s the date", "today s date":
		return Action{}, time.Now().Format("Today is Monday, January 2."), true
	case "hello", "hi", "hey", "hello opendive":
		return Action{}, "I'm listening. How can I help?", true
	case "help", "what can you do":
		return Action{}, voiceCapabilityHelp(), true
	}
	if !strings.HasPrefix(strings.ToLower(text), "type ") {
		text = strings.TrimRight(text, "!?")
	}
	a, known := localCommand(text)
	if !known {
		return Action{}, "", false
	}
	reply, allowed := voiceCapability(a)
	if !allowed {
		return Action{}, reply, true
	}
	return a, reply, true
}

var voiceSeparator = regexp.MustCompile(`(?i)\b(?:and\s+)?then\b`)

// A sequence is local-only. Validate every step before performing any work.
// Dictation keeps its entire literal payload, including the word "then".
func voicePlan(raw string) ([]Action, string, bool) {
	a, reply, known := voiceIntent(raw)
	if a.Kind == "type" || !voiceSeparator.MatchString(raw) {
		if a.Kind == "" {
			return nil, reply, known
		}
		return []Action{a}, reply, true
	}
	const unsupported = "That sequence needs the console. Try two or three local commands."
	parts := voiceSeparator.Split(raw, 4)
	if len(parts) > 3 {
		return nil, unsupported, true
	}
	steps := make([]Action, 0, len(parts))
	for i, part := range parts {
		step, _, ok := voiceIntent(strings.Trim(part, " ,.!?"))
		// A launch can move focus asynchronously. Never follow it with input.
		if !ok || step.Kind == "" || step.Kind == "type" || (step.Kind == "open" && i != len(parts)-1) {
			return nil, unsupported, true
		}
		steps = append(steps, step)
	}
	return steps, "Done.", true
}

const modelErrorReply = "I couldn't get a reply. Check your model settings."
const privacyReply = "I skipped that for privacy."

// A cue is valid for a single recognition result. Never treat ambient speech
// as a follow-up just because an earlier turn was addressed to the model.
func modelQuestion(raw string) string {
	if _, ok := desktopPhrase(raw); ok || screenIntent(raw) != "" {
		return ""
	}
	q, addressed := wakeCommand(raw)
	if !addressed || privateText(raw) {
		return ""
	}
	if _, _, local := voicePlan(raw); local {
		return ""
	}
	return q
}

func (v *conversation) respond(ctx context.Context, q, prior string, focus voiceFocus) string {
	return v.respondTurn(ctx, q, prior, focus, &voiceEvent{}, time.Time{})
}
func (v *conversation) respondTurn(ctx context.Context, q, prior string, focus voiceFocus, event *voiceEvent, blockedUntil time.Time) string {
	if goal, ok := desktopPhrase(q); ok {
		if v.desktop == nil || v.focus == nil || !focus.matches(v.focus()) {
			return "Desktop focus changed. Please try again."
		}
		return v.desktop(ctx, goal)
	}
	if intent := screenIntent(q); intent != "" {
		if strings.HasPrefix(intent, "local:") && v.focus != nil && !focus.matches(v.focus()) {
			return "Focus changed. Please ask again."
		}
		if v.screen == nil {
			return "Screen access unavailable."
		}
		return v.screen(ctx, intent)
	}
	if privateTurn(v.providerKey, prior, q) {
		return privacyReply
	}
	steps, reply, known := voicePlan(q)
	if known {
		for i, a := range steps {
			// Allow posted input to take effect before rechecking the target.
			if i > 0 {
				select {
				case <-ctx.Done():
					return ""
				case <-time.After(120 * time.Millisecond):
				}
			}
			if ctx.Err() != nil {
				return ""
			}
			if _, addressed := wakeCommand(q); a.Kind == "type" && !addressed {
				return "Say OpenDive before typing."
			}
			// Even media and launch steps in a sequence are bound to the
			// original desktop. Single global commands remain independent.
			bound := len(steps) > 1 || (a.Kind != "open" && a.Kind != "media")
			if bound && (v.focus == nil || !focus.matches(v.focus())) {
				return "I canceled that because focus changed or couldn't be verified."
			}
			if ctx.Err() != nil {
				return ""
			}
			if err := v.act(ctx, a, focus); err != nil {
				if errors.Is(err, needAccess) {
					return "Input off. Type the command to allow it."
				}
				if a.Kind == "media" && (a.Key == "pause" || a.Key == "play") {
					return "I couldn't control playback. Check your media player."
				}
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
	// Leave time to deliver the timeout diagnosis before the turn expires.
	questionCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	answer, err := v.answer(questionCtx, q, prior)
	if ctx.Err() != nil {
		return ""
	}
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

// Desktop recognition can split the same spoken name in two ways.
// Normalize only the echo comparison, never the user's command.
var echoNames = strings.NewReplacer("opendive", "open dive", "notepad", "note pad")

func echoWords(text string) string {
	words := normalizedSpeech(text)
	if words == "" {
		return ""
	}
	return " " + echoNames.Replace(words) + " "
}

const followUpWindow = 45 * time.Second

// Only this loop changes the active turn. Cancellation stops the underlying
// process/request and the sequence check discards late completions as well.
func barCommand(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return ""
	}
	if _, ok := wakeCommand(text); !ok {
		text = "OpenDive " + text
	}
	return text
}

func (v *conversation) loop() string {
	var seq uint64
	var nextCue time.Time
	var editing, waitOnset bool
	var focus voiceFocus

	var interrupt context.CancelFunc
	var pending, current, prior, echo, phase string
	// Recognition may deliver the last fragment of a stopped reply while
	// its replacement is already playing. Keep that fragment match local,
	// bounded to one reply, and separate from provider context.
	var trailingEcho string
	var echoExpiry <-chan time.Time
	finishEcho := func() {
		if echo != "" {
			trailingEcho, echo = echo, ""
			echoExpiry = time.After(1200 * time.Millisecond)
		}
	}
	var priorUntil, turnUntil time.Time
	var expiry <-chan time.Time
	forget := func() {
		prior, expiry, priorUntil = "", nil, time.Time{}
	}
	remember := func(text string, until time.Time) {
		forget()
		if text != "" && time.Now().Before(until) && !privateTurn(v.providerKey, "", text) {
			prior, priorUntil = briefContext(text), until
			expiry = time.After(time.Until(until))
		}
	}
	// The expiry timer can become ready alongside another event. Never use
	// an expired exchange just because select chose the other event first.
	expire := func() {
		if prior != "" && !time.Now().Before(priorUntil) {
			forget()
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
	var captionVisible bool
	set := func(state, text string) { phase = state; captionVisible = text != ""; v.publish(state, text) }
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
		finishEcho()
		echo = echoWords(text)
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
			finishEcho()
		}
		if phase == "Thinking" && v.answer != nil {
			if question := modelQuestion(current); question != "" {
				// A pause cannot renew an older exchange. Explicit corrections
				// replace the old subject if interrupted before an answer.
				until := turnUntil
				if prior != "" && !strings.HasPrefix(normalizedSpeech(question), "actually ") {
					question = prior + " " + question
					if priorUntil.Before(until) {
						until = priorUntil
					}
				}
				remember(question, until)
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
			if phase == "Speaking" || (phase == "Listening" && captionVisible) {
				cancel()
				set("Listening", "")
			}
		case <-echoExpiry:
			trailingEcho, echoExpiry = "", nil
		case <-expiry:
			forget()
		case <-deadline:
			if phase == "Thinking" {
				// A provider may ignore cancellation. Retire the turn on
				// schedule so a late reply cannot be spoken or remembered.
				current = ""
				cancel()
				set("Listening", "")
				continue
			}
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
			expire()
			if screenIntent(current) == "" && privateTurn(v.providerKey, prior, current) {
				forget()
				current, echo = "private", ""
			}
			set("Thinking", "")
			turnUntil = time.Now().Add(followUpWindow)
			ctx, stop := context.WithDeadline(v.ctx, turnUntil)
			interrupt = stop
			arm(time.Until(turnUntil))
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
			expire()
			// A native edit owns the turn until submission or blur. A late
			// recognizer result needs a fresh onset before it can act.
			switch e.kind {
			case "edit", "blur", "typed":
				editing = e.kind == "edit"
				waitOnset = true
				finishEcho()
				cancel()
				forgetReply()
				clearRetry()
				draft, watchFocus, dropDraftResult = nil, nil, false
				pending, current, focus = "", "", voiceFocus{}
				if e.kind != "typed" {
					set("Listening", "")
					continue
				}
				focus = e.focus
				pending = barCommand(e.text)
				if pending == "" {
					set("Listening", "")
					continue
				}
				set("Finishing", "")
				arm(v.settle)
				continue
			case "start", "partial", "final", "empty", "uncertain", "rejected":
				if e.kind == "final" && normalizedSpeech(e.text) == "stop listening" {
					return ""
				}
				if e.kind == "final" && normalizedSpeech(e.text) == "stop sharing" {
					e.text = "OpenDive stop sharing"
				}
				if editing {
					continue
				}
				if e.kind == "start" {
					waitOnset = false
				}
				if waitOnset {
					continue
				}
			}
			switch e.kind {
			case "ready":
				set("Listening", "")
			case "decoding":
				if phase == "Hearing" {
					set("Hearing", "Transcribing…")
					arm(22 * time.Second)
				}
			case "silent":
				if phase == "Listening" && !editing && draft == nil && !captionVisible {
					set("Listening", "No sound · check default mic")
				}
			case "error":
				return e.text
			case "rejected", "uncertain":
				focus = voiceFocus{}
				dropDraftResult = false
				if draft != nil || phase == "Thinking" || phase == "Speaking" {
					continue
				}
				if modelQuestion(pending) != "" {
					set("Finishing", "")
					arm(v.settle)
					continue
				}
				pending = ""
				disarm()
				if time.Now().Before(nextCue) {
					if phase == "Hearing" {
						set("Listening", "")
					}
					continue
				}
				nextCue = time.Now().Add(5 * time.Second)
				cue := "Please try again."
				if e.kind == "uncertain" {
					cue = "Not sure. Please repeat."
				}
				if mode == "captions" {
					set("Listening", cue)
					continue
				}
				cancel()
				echo = echoWords(cue)
				set("Speaking", cue)
				ctx, stop := context.WithCancel(v.ctx)
				interrupt = stop
				go func(n uint64) {
					defer stop()
					_ = v.say(ctx, cue)
					v.send(voiceEvent{kind: "spoken", text: cue, turn: n})
				}(seq)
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
					// Detection alone is insufficient to retire a provider response.
					if phase == "Thinking" && modelQuestion(current) != "" {
						continue
					}
					if phase != "Speaking" {
						listen()
					}
					continue
				}
				cmd := e.text
				if rest, ok := wakeCommand(cmd); ok {
					cmd = rest
				}
				command := normalizedSpeech(cmd)
				control := false
				if e.kind == "final" {
					switch command {
					case "stop listening", "go to sleep", "turn off microphone", "end session", "stop talking", "stop speaking", "hold on", "quiet", "pause", "stop", "cancel", "never mind", "nevermind", "forget that", "continue", "repeat", "speak replies", "retry":
						control = true
					}
				}
				words := echoWords(e.text)
				if e.kind == "empty" || words == "" || (!control && (strings.Contains(echo, words) || strings.Contains(trailingEcho, words))) {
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
				if v.requireWake && draft == nil {
					_, addressed := wakeCommand(e.text)
					if !addressed && command != "stop" && command != "stop listening" && command != "cancel" && command != "turn off microphone" {
						if e.kind == "final" {
							focus = voiceFocus{}
							if phase == "Hearing" {
								disarm()
								pending = ""
								set("Listening", "Say OpenDive first.")
							}
						}
						continue
					}
				}
				if e.kind == "partial" {
					if phase == "Thinking" {
						continue
					}
					if phase != "Hearing" {
						listen()
					}
					continue
				}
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
					pending = retryQuestion
					remember(retryContext, retryExpires)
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
					forget()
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
					if phase == "Thinking" {
						listen()
					} else {
						mode = "captions"
					}
					finishEcho()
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
					finishEcho()
					forgetReply()
					cancel()
					focus = voiceFocus{}
					pending, current, echo = "", "", ""
					forget()
					set("Listening", "")
					continue
				}
				if phase != "Hearing" {
					listen()
				}
				// A second recognition result replaces a cued phrase. Appending
				// uncued fragments could leak a bystander into a model request.
				if screenIntent(e.text) != "" {
					forget()
					pending = e.text
				} else if privateTurn(v.providerKey, pending, e.text) || privateTurn(v.providerKey, prior, e.text) {
					forget()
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
						forget()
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
				if e.text == "" || !time.Now().Before(turnUntil) {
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
						retryExpires = turnUntil
						if prior != "" && priorUntil.Before(retryExpires) {
							retryExpires = priorUntil
						}
						if time.Now().Before(blockedUntil) {
							e.text += " Say retry in " + time.Until(blockedUntil).Round(time.Second).String() + "."
						} else {
							e.text += " Say retry to try again."
						}
					}
					forget()
				} else if e.text == privacyReply || e.text == modelErrorReply {
					forget()
				} else if q := modelQuestion(current); q != "" && v.answer != nil {
					remember(q+" / "+e.text, time.Now().Add(followUpWindow))
				} else {
					forget()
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
				finishEcho()
				set("Listening", e.text)
			}
		}
	}
}
