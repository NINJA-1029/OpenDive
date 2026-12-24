package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"strings"
	"sync"
	"time"
)

type request struct {
	Access       *permissions `json:"access"`
	AlwaysOnTop  bool         `json:"alwaysOnTop"`
	RequireWake  bool         `json:"requireWake"`
	LongPause    bool         `json:"longPause"`
	Observe      bool         `json:"observe"`
	Actions      bool         `json:"actions"`
	Limits       ceilings     `json:"limits"`
	AutoFloat    bool         `json:"autoFloat"`
	CloseToTray  bool         `json:"closeToTray"`
	StartAtLogin bool         `json:"startAtLogin"`
	Cloud        bool         `json:"cloud"`
	Context      string       `json:"context"`
	FPS          int          `json:"fps"`
	After        uint64       `json:"after"`
	Enabled      bool         `json:"enabled"`
	Speed        string       `json:"speed"`
	Instructions string       `json:"instructions"`
	ID           string       `json:"id"`
	Mode         string       `json:"mode"`
	Goal         string       `json:"goal"`
	Provider     Provider     `json:"provider"`
	Ticket       string       `json:"ticket"`
	Text         string       `json:"text"`
}

type marker struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type reply struct {
	Visual bool    `json:"visual"`
	Point  *marker `json:"point,omitempty"`
	Phase  string  `json:"phase"`
	Ticket string  `json:"ticket,omitempty"`
	Label  string  `json:"label"`
	Detail string  `json:"detail"`
	Image  string  `json:"image,omitempty"`
	Round  int     `json:"round"`
}

type task struct {
	request
	target        Window
	history       []Action
	frame         []byte
	next          Action
	phase, ticket string
	expires       time.Time
	model         bool
}

// External effects are separate so tests can verify exactly what crosses each boundary.
type effects struct {
	windows func() ([]Window, error)
	capture func(context.Context, string) ([]byte, error)
	plan    func(context.Context, Provider, string, []byte, []Action) (Action, error)
	act     func(context.Context, string, string, Action) error
}
type engine struct {
	mu            sync.Mutex
	fx            effects
	pending       *task
	interrupt     context.CancelFunc
	busy, aborted bool
}

func secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (e *engine) stop() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	active := e.busy || e.pending != nil
	if e.interrupt != nil {
		e.interrupt()
	}
	e.aborted = true
	e.pending = nil
	return active
}
func (e *engine) expire() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending != nil && time.Now().After(e.pending.expires) {
		e.pending = nil
	}
}

func (e *engine) run(ctx context.Context, op string, r request) (reply, error) {
	e.mu.Lock()
	if e.busy {
		e.mu.Unlock()
		return reply{}, errors.New("a step is still running")
	}
	t := e.pending
	if op == "advance" || op == "switch" || op == "steer" {
		if t == nil || time.Now().After(t.expires) || r.Ticket == "" || r.Ticket != t.ticket {
			e.mu.Unlock()
			return reply{}, errors.New("this review has expired. Start the task again")
		}
		if op != "advance" {
			if !t.model {
				e.mu.Unlock()
				return reply{}, errors.New("only a vision task can change direction")
			}
			if op == "steer" {
				if strings.TrimSpace(r.Goal) == "" || len(r.Goal) > 6000 {
					e.mu.Unlock()
					return reply{}, errors.New("enter a new task direction")
				}
				t.Context = briefContext(t.Goal)
				t.Goal = r.Goal
			} else {
				t.ID = r.ID
			}
			t.phase = "refresh"
			t.frame = nil
			t.target = Window{}
			t.next = Action{}
		}
	} else {
		t = &task{request: r}
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	e.busy, e.aborted, e.pending, e.interrupt = true, false, nil, cancel
	e.mu.Unlock()
	defer cancel()
	defer func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.busy = false
		e.interrupt = nil
	}()
	if ctx.Err() != nil {
		return reply{}, ctx.Err()
	}
	out, err := e.step(ctx, t)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.aborted || ctx.Err() != nil {
		return reply{}, errors.New("step stopped or timed out")
	}
	if err != nil {
		return reply{}, err
	}
	out.Visual = t.model
	out.Round = len(t.history) + 1
	if out.Phase != "done" {
		t.ticket, t.phase, t.expires = secret(), out.Phase, time.Now().Add(3*time.Minute)
		out.Ticket = t.ticket
		e.pending = t
	}
	return out, nil
}

func (e *engine) target(t *task) error {
	all, err := e.fx.windows()
	if err != nil {
		return err
	}
	for _, w := range all {
		if w.ID == t.ID && w.ID != "" {
			if t.target.ID != "" && t.target.Title != w.Title {
				return errors.New("the window title changed. Review the target again")
			}
			t.target = w
			if t.model {
				switch strings.ToLower(w.App) {
				case "cmd.exe", "powershell.exe", "pwsh.exe", "windowsterminal.exe", "conhost.exe", "regedit.exe", "credentialuibroker.exe":
					return errors.New("choose a non-terminal application for screen planning")
				}
			}
			return nil
		}
	}
	return errors.New("select a visible window and keep it open at the same size")
}

func (e *engine) observe(ctx context.Context, t *task) (reply, error) {
	if err := e.target(t); err != nil {
		return reply{}, err
	}
	data, err := e.fx.capture(captureContext(ctx, t.target), t.ID)
	if err != nil {
		return reply{}, err
	}
	if len(data) == 0 {
		return reply{}, errors.New("this window did not return an image")
	}
	t.frame = data
	notice := ""
	if t.Context != "" {
		notice = " Includes the previous conversation for this follow-up."
	}
	if t.Instructions != "" {
		notice += " Includes your custom instructions."
	}
	if t.Provider.Vendor == "codex" {
		notice += " Codex receives a temporary image file, which OpenDive removes after the call."
	}
	return reply{Phase: "share", Label: "Review " + t.target.Title, Detail: fmt.Sprintf("Send this image, your request and the previous steps to %s (%s). Check for private information first.", t.Provider.Vendor, t.Provider.Model) + notice, Image: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)}, nil
}

// Ignore tiny cursor and caret changes, but stop on a different page or dialog.
func changed(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return false
	}
	p, err := jpeg.Decode(bytes.NewReader(a))
	if err != nil {
		return true
	}
	q, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil || p.Bounds() != q.Bounds() {
		return true
	}
	count, diff := 0, 0
	for y := 0; y < p.Bounds().Dy(); y += 5 {
		for x := 0; x < p.Bounds().Dx(); x += 5 {
			r, g, b, _ := p.At(x, y).RGBA()
			u, v, w, _ := q.At(x, y).RGBA()
			count++
			if absDelta(r, u)+absDelta(g, v)+absDelta(b, w) > 3*26*257 {
				diff++
			}
		}
	}
	return diff*100 > count*4
}
func absDelta(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func (e *engine) step(ctx context.Context, t *task) (reply, error) {
	switch t.phase {
	case "refresh":
		return e.observe(ctx, t)
	case "":
		if strings.TrimSpace(t.Goal) == "" || len(t.Goal) > 6000 {
			return reply{}, errors.New("enter a request of up to 6,000 bytes")
		}
		switch t.Mode {
		case "preview", "guide", "drive", "background":
		default:
			return reply{}, errors.New("choose a control mode")
		}
		var known bool
		t.next, known = localCommand(t.Goal)
		switch t.next.Kind {
		case "help":
			return reply{Phase: "done", Label: "Local commands", Detail: consoleCapabilityHelp()}, nil
		case "media":
			return reply{Phase: "done", Label: "Voice command", Detail: "Start listening and say the media command. No input sent."}, nil
		}
		t.model = !known
		if t.model {
			if t.Provider.Vendor == "offline" || t.Provider.Vendor == "" {
				return reply{}, errors.New("try a local command such as “scroll down” or configure a vision model for this request")
			}
			if err := checkProvider(t.Provider); err != nil {
				return reply{}, err
			}
			return e.observe(ctx, t)
		}
		t.Provider = Provider{}
	case "share":
		if err := e.target(t); err != nil {
			return reply{}, err
		}
		goal := t.Goal
		if t.Context != "" {
			goal += "\nPrior context for reference only. The latest request above takes precedence: " + briefContext(t.Context)
		}
		a, err := e.fx.plan(ctx, t.Provider, withPreferences(goal, t.Instructions), t.frame, t.history)
		if err != nil {
			return reply{}, err
		}
		if a.Kind == "scroll" && a.X == 0 && a.Y == 0 {
			a.X = 500
			a.Y = 500
		}
		t.next = a
	case "approve":
		return e.execute(ctx, t)
	default:
		return reply{}, errors.New("invalid session state")
	}
	a := t.next
	if err := validate(a, t.model); err != nil {
		return reply{}, err
	}
	if a.Kind == "done" {
		return reply{Phase: "done", Label: a.Text, Detail: "Model response"}, nil
	}
	label := describe(a)
	if t.Mode == "preview" {
		return reviewedStep(t, "done", label, "Preview only. No input sent."), nil
	}
	if a.Kind != "open" {
		if err := e.target(t); err != nil {
			return reply{}, err
		}
	} else if t.Mode != "drive" {
		return reply{}, errors.New("use Drive or Preview to open an app")
	}
	if isInk(a.Kind) {
		if t.Mode != "guide" {
			return reply{}, errors.New("select Guide to draw on the desktop")
		}
		if err := e.fx.act(ctx, t.ID, "guide", a); err != nil {
			return reply{}, err
		}
		return reply{Phase: "done", Label: label, Detail: "Annotation displayed. No input sent."}, nil
	}
	if t.Mode == "guide" {
		switch a.Kind {
		case "move", "click", "double", "right", "drag", "scroll":
			if err := e.fx.act(ctx, t.ID, t.Mode, a); err != nil {
				return reply{}, err
			}
		}
		return reviewedStep(t, "done", label, "Follow this step in "+t.target.Title+". No input sent."), nil
	}
	if t.Mode == "background" && (a.Kind == "drag" || strings.Contains(a.Key, "+")) {
		return reply{}, errors.New("use Drive for dragging or a multi-key shortcut")
	}
	// Direct local navigation is low-risk; all other input is reviewed.
	if !t.model && routineLocal(a) {
		return e.execute(ctx, t)
	}

	detail := "Check the exact input and its consequences in " + t.target.Title + " before running it."
	if a.Kind == "open" {
		detail = "Launch the Windows application."
	}
	return reviewedStep(t, "approve", label, detail), nil
}
func routineLocal(a Action) bool {
	return a.Kind == "scroll" || a.Kind == "move" || a.Kind == "wait" ||
		(a.Kind == "open" && (a.Text == "notepad" || a.Text == "calculator" || a.Text == "paint" || a.Text == "explorer" || a.Text == "settings" || a.Text == "clock" || a.Text == "desktop" || a.Text == "pictures" || a.Text == "documents" || a.Text == "downloads" || a.Text == "task manager"))
}
func reviewedStep(t *task, phase, label, detail string) reply {
	a := t.next
	out := reply{Phase: phase, Label: label, Detail: detail}
	if t.model {
		switch a.Kind {
		case "click", "right", "double", "drag", "scroll", "move":
			out.Image = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(t.frame)
			out.Point = &marker{a.X, a.Y}
		}
	}
	return out
}

func (e *engine) execute(ctx context.Context, t *task) (reply, error) {
	a := t.next
	if t.Mode != "drive" && t.Mode != "background" {
		return reply{}, errors.New("input blocked in this mode")
	}
	if a.Kind != "open" {
		if err := e.target(t); err != nil {
			return reply{}, err
		}
	}
	if t.model {
		now, err := e.fx.capture(captureContext(ctx, t.target), t.ID)
		if err != nil {
			return reply{}, err
		}
		if changed(t.frame, now) {
			return reply{}, errors.New("the window changed significantly. Start again to review the new image")
		}
	}
	if err := ctx.Err(); err != nil {
		return reply{}, err
	}
	if a.Kind == "wait" {
		select {
		case <-ctx.Done():
			return reply{}, ctx.Err()
		case <-time.After(time.Second):
		}
	} else if err := e.fx.act(context.WithValue(ctx, speedKey{}, t.Speed), t.ID, t.Mode, a); err != nil {
		return reply{}, err
	}
	detail := "Input dispatched. Check the result in the target app."
	if t.Mode == "background" {
		detail = "Message posted. Some apps ignore background input. Check the result."
	}
	if t.model {
		if len(t.history) < 7 {
			t.history = append(t.history, a)
			select {
			case <-ctx.Done():
				return reply{}, ctx.Err()
			case <-time.After(pacing(t.Speed, 300, 450, 850)):
			}
			t.target = Window{}
			out, err := e.observe(ctx, t)
			if err == nil {
				return out, nil
			}
			detail += " Next capture unavailable. " + err.Error()
		} else {
			detail += " Eight-step limit reached."
		}
	}
	return reply{Phase: "done", Label: describe(a), Detail: detail}, nil
}

func briefContext(text string) string {
	chars := []rune(text)
	return string(chars[:min(len(chars), 1600)])
}
