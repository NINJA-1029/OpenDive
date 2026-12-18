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
	kind, text string
	turn       uint64
}

// Bind input to the native window and control present at speech onset.
// No window title, screenshot or field contents enter the conversation.
type voiceFocus struct {
	window, thread, control uintptr
	pid                     uint32
}

func (f voiceFocus) matches(next voiceFocus) bool {
	return f.window != 0 && f.thread != 0 && f.pid != 0 && f.control != 0 && f == next
}

type conversation struct {
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	events      chan voiceEvent
	focus       func() voiceFocus
	act         func(context.Context, Action, voiceFocus) error
	providerKey string
	answer      func(context.Context, string, string) (string, error)
	say         func(context.Context, string) error
	publish     func(string, string)
	settle      time.Duration
}

func (v *conversation) send(e voiceEvent) {
	select {
	case v.events <- e:
	case <-v.ctx.Done():
	}
}

func (s *service) startAssistant(r request) error {
	if s.detached.Load() {
		return errors.New("reopen the console first")
	}
	p := r.Provider
	if p.Vendor != "offline" && p.Vendor != "" && (p.Vendor == "local" || r.Cloud) {
		if err := checkProvider(p); err != nil {
			return err
		}
	} else {
		p = Provider{Vendor: "offline"}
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
		focus: foregroundFocus, act: voiceAction, say: say, settle: 350 * time.Millisecond,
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

var privateSpeech = regexp.MustCompile(`(?i)\b(pass[ -]?(word|code|phrase)|pin|otp|access code|recovery (code|phrase)|seed phrase|auth(entication)? code|two factor|routing number|ssn|one[ -]?time|verification|security code|secret|token|api[ _-]?key|bearer|ssh[ -]?key|private|sensitive|credentials?|login|sign in|bank(ing)?|account|card|cvv|payment|pay|transfer|purchase|buy|social security|aadhaar|passport|address|phone|e-?mail|clipboard|medical|health record|salary|tax|messages?|inbox|contacts?|screenshot|screen|files?|documents?|upload|share|send|delete|remove|format disk|terminal|powershell|command prompt)\b|@|https?://|[a-z0-9_-]{24,}|(\d[ .-]*){4,}|((zero|one|two|three|four|five|six|seven|eight|nine)[ ,-]+){3}(zero|one|two|three|four|five|six|seven|eight|nine)\b`)

// Recognizers can return native-script keywords and decimal digits. Keep this
// a conservative local heuristic; a cue is still required for every question.
var privateTerms = regexp.MustCompile(`(?i)contrase[nñ]a|mot de passe|passwort|senha|पासवर्ड|गुप्त कोड|கடவுச்சொல்|密码|密碼|كلمة المرور`)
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

func privateText(s string) bool {
	if len(s) > 2400 || strings.IndexFunc(s, unicode.IsControl) >= 0 || privateTerms.MatchString(s) {
		return true
	}
	if strings.IndexFunc(s, unicode.IsDigit) >= 0 {
		s = spokenDate.ReplaceAllStringFunc(s, maskCalendarDate)
		s = strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return '0'
			}
			return r
		}, s)
	}
	return privateSpeech.MatchString(s) || privateSpeech.MatchString(normalizedSpeech(s))
}

// A recognizer can split a credential at a word boundary. Screen both
// fragments independently and together, without sending the joined text.
func privateExchange(prior, q string) bool {
	return privateText(q) || prior != "" && (privateText(prior) || privateText(prior+" "+q))
}

func (v *conversation) blocked(prior, raw string) bool {
	q := raw
	if rest, ok := wakeCommand(raw); ok {
		if privateText(raw) {
			return true
		}
		q = rest
	}
	return privateExchange(prior, q) || len(v.providerKey) >= 8 && strings.Contains(prior+q, v.providerKey)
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
	if v.blocked(prior, q) {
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
	answer, err := v.answer(ctx, q, prior)
	if err != nil {
		return modelErrorReply
	}
	if v.blocked(q, answer) {
		return privacyReply
	}
	return answer
}

// Only this loop changes the active turn. Cancellation stops the underlying
// process/request and the sequence check discards late completions as well.
func (v *conversation) loop() string {
	var seq uint64
	var focus voiceFocus
	bound := false
	var interrupt context.CancelFunc
	var pending, current, prior, echo, phase string
	var until, echoUntil time.Time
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
	listen := func() {
		if phase == "Speaking" {
			echoUntil = time.Now().Add(900 * time.Millisecond)
		}
		if phase == "Thinking" && v.answer != nil {
			if question := modelQuestion(current); question != "" {
				prior = briefContext(strings.TrimSpace(prior + " " + question))
				until = time.Now().Add(45 * time.Second)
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
		case <-deadline:
			bound = false
			disarm()
			if phase == "Hearing" || pending == "" {
				pending = ""
				set("Listening", "")
				continue
			}
			cancel()
			current, pending = pending, ""
			if time.Now().After(until) {
				prior = ""
			} else if prior != "" && v.blocked(prior, current) {
				// Discard before an interruption can promote this turn to context.
				prior, current = "", "private"
			}
			set("Thinking", "")
			ctx, stop := context.WithTimeout(v.ctx, 45*time.Second)
			interrupt = stop
			go func(n uint64, q, contextText string, target voiceFocus) {
				defer stop()
				result := v.respond(ctx, q, contextText, target)
				v.send(voiceEvent{"answer", result, n})
			}(seq, current, prior, focus)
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
				if e.kind == "empty" {
					bound = false
				} else if v.focus != nil && (!bound || (e.kind == "start" && pending == "")) {
					focus, bound = v.focus(), true
				}
				// During playback wait for the first non-echo hypothesis. A headset
				// remains preferable on machines without acoustic echo cancellation.
				if e.kind == "start" {
					if phase != "Speaking" {
						listen()
					}
					continue
				}
				if e.kind == "empty" {
					if phase == "Hearing" {
						pending = ""
						disarm()
						set("Listening", "")
					}
					continue
				}
				words := normalizedSpeech(e.text)
				if words == "" {
					continue
				}
				if words != "stop" && words != "stop listening" && words != "cancel" && words != "forget that" && words != "stop talking" &&
					(phase == "Speaking" || time.Now().Before(echoUntil)) && strings.Contains(" "+echo+" ", " "+words+" ") {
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
				switch normalizedSpeech(cmd) {
				case "stop listening", "go to sleep", "turn off microphone", "end session":
					return ""
				case "stop talking", "stop speaking", "hold on", "quiet", "pause":
					// Preserve only addressed context, with its existing expiry.
					if phase == "Thinking" || phase == "Speaking" {
						listen()
					}
					cancel()
					bound = false
					pending, current = "", ""
					set("Listening", "")
					continue
				case "stop", "cancel", "never mind", "nevermind", "forget that":
					cancel()
					bound = false
					pending, current, prior, echo = "", "", "", ""
					set("Listening", "")
					continue
				}
				if phase != "Hearing" {
					listen()
				}
				// A second recognition result replaces a cued phrase. Appending
				// uncued fragments could leak a bystander into a model request.
				if v.blocked(pending, e.text) {
					prior = ""
					pending = "private"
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
					if v.blocked("", pending) {
						prior = ""
						pending = "private"
					}
				}
				set("Finishing", "")
				arm(v.settle)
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
				if e.text == privacyReply || e.text == modelErrorReply {
					prior = ""
				} else if q := modelQuestion(current); q != "" && v.answer != nil {
					prior = briefContext(q + " / " + e.text)
					until = time.Now().Add(45 * time.Second)
				} else {
					prior = ""
				}
				current = ""
				cancel()
				echo = normalizedSpeech(e.text)
				set("Speaking", e.text)
				ctx, stop := context.WithCancel(v.ctx)
				interrupt = stop
				go func(n uint64, text string) {
					defer stop()
					if err := v.say(ctx, text); err != nil {
						text = "Playback unavailable. " + text
					}
					v.send(voiceEvent{"spoken", text, n})
				}(seq, e.text)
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
