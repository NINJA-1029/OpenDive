package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCommandLanguage(t *testing.T) {
	for phrase, want := range map[string]Action{
		"Scroll down two.":       {Kind: "scroll", Amount: 2},
		"type Fin.":              {Kind: "type", Text: "Fin."},
		"type Hi  வணக்கம்!":      {Kind: "type", Text: "Hi  வணக்கம்!"},
		"Open File Explorer":     {Kind: "open", Text: "explorer"},
		"press control shift t":  {Kind: "press", Key: "ctrl+shift+t"},
		"Next Tab":               {Kind: "press", Key: "ctrl+tab"},
		"scroll up 7":            {Kind: "scroll", Amount: -7},
		"drag 5 27 to 700 900":   {Kind: "drag", X: 5, Y: 27, X2: 700, Y2: 900},
		"double click 0, 1000":   {Kind: "double", Y: 1000},
		"right click at 150 200": {Kind: "right", X: 150, Y: 200},
		"click 10 10":            {Kind: "click", X: 10, Y: 10},
		"zoom in":                {Kind: "press", Key: "ctrl+="},
	} {
		got, ok := localCommand(phrase)
		if !ok || want != got || validate(got, false) != nil {
			t.Errorf("%q: %#v", phrase, got)
		}
	}
	for _, s := range []string{"open cmd", "open calculator & del", "click 50 50 then press enter", "wait; echo", ""} {
		if _, ok := localCommand(s); ok {
			t.Error("accepted", s)
		}
	}
}

func TestRejectUnsafeActions(t *testing.T) {
	for _, a := range []Action{{Kind: "open", Text: "paint"}, {Kind: "shell"}, {Kind: "click", X: -1}, {Kind: "drag", X2: 1001}, {Kind: "scroll", Amount: 4, X: 1030}, {Kind: "type", Text: "line\nbreak"}, {Kind: "type", Text: "abc\u202e"}, {Kind: "type", Text: strings.Repeat("a", 1001)}, {Kind: "scroll", Amount: -13}, {Kind: "done"}} {
		if validate(a, true) == nil {
			t.Errorf("accepted %#v", a)
		}
	}
	for _, k := range []string{"shift+ctrl+esc", "ctrl+alt+space", "alt+shift+tab", "alt+ctrl+delete", "win+r", "alt+f4", "ctrl+ctrl+s", "enter+x", "alt+", "unknown"} {
		if validate(Action{Kind: "press", Key: k}, true) == nil {
			t.Error("accepted", k)
		}
	}
}

type fixture struct {
	engine
	window         Window
	sent, captures int
	actions        []string
	next           Action
	pixels         []byte
}

func setupFixture() *fixture {
	f := &fixture{window: Window{ID: "editor", App: "editor.exe", Title: "Untitled"}, next: Action{Kind: "click", X: 201, Y: 600}, pixels: []byte("frame")}
	f.fx = effects{
		windows: func() ([]Window, error) { return []Window{f.window}, nil },
		capture: func(context.Context, string) ([]byte, error) { f.captures++; return f.pixels, nil },
		plan: func(_ context.Context, _ Provider, _ string, _ []byte, _ []Action) (Action, error) {
			f.sent++
			return f.next, nil
		},
		act: func(_ context.Context, id, mode string, a Action) error {
			f.actions = append(f.actions, id+" "+mode+" "+a.Kind)
			return nil
		},
	}
	return f
}
func (f *fixture) must(t *testing.T, r request, phase string) reply {
	t.Helper()
	op := "start"
	if r.Ticket != "" {
		op = "advance"
	}
	res, err := f.run(context.Background(), op, r)
	if err != nil || res.Phase != phase {
		t.Fatalf("want %s, got %v %v", phase, res, err)
	}
	return res
}
func (f *fixture) reject(t *testing.T, ticket string) {
	t.Helper()
	if _, err := f.run(context.Background(), "advance", request{Ticket: ticket}); err == nil {
		t.Error("unexpected success")
	}
}
func visual() request {
	return request{ID: "editor", Goal: "Locate the search field", Mode: "drive", Provider: Provider{Vendor: "local", Model: "test", Endpoint: "http://127.0.0.1:1234/v1"}}
}

func TestInputRequiresUniqueApproval(t *testing.T) {
	f := setupFixture()
	r := request{Goal: "type Hello", Mode: "preview"}
	f.must(t, r, "done")
	if len(f.actions) != 0 || f.sent != 0 || f.captures != 0 {
		t.Fatal("preview caused side effects")
	}
	r.Mode = "drive"
	r.ID = "editor"
	a := f.must(t, r, "approve")
	f.reject(t, "bad")
	if len(f.actions) != 0 {
		t.Fatal("approval bypassed")
	}
	f.must(t, request{Ticket: a.Ticket, Mode: "background", Goal: "click 1 1"}, "done")
	f.reject(t, a.Ticket)
	if len(f.actions) != 1 || f.actions[0] != "editor drive type" {
		t.Fatal(f.actions)
	}
	a = f.must(t, r, "approve")
	f.stop()
	f.reject(t, a.Ticket)
	a = f.must(t, r, "approve")
	f.pending.expires = time.Now().Add(-time.Second)
	f.reject(t, a.Ticket)
	a = f.must(t, r, "approve")
	f.window.Title = "Something else"
	f.reject(t, a.Ticket)
	if len(f.actions) != 1 {
		t.Fatal("stale input")
	}
}

func TestVisionRequiresFreshConsent(t *testing.T) {
	f := setupFixture()
	s := f.must(t, visual(), "share")
	if f.captures != 1 || f.sent != 0 || s.Image == "" {
		t.Fatal("unexpected sharing")
	}
	a := f.must(t, request{Ticket: s.Ticket}, "approve")
	if a.Image != s.Image || a.Point == nil || a.Point.X != 201 || a.Point.Y != 600 {
		t.Fatal("missing action marker")
	}
	if f.sent != 1 || len(f.actions) > 0 || a.Ticket == s.Ticket {
		t.Fatal("action bypassed review")
	}
	f.reject(t, s.Ticket)
	second := f.must(t, request{Ticket: a.Ticket}, "share")
	if second.Round != 2 || f.captures != 3 || f.sent != 1 || len(f.actions) != 1 {
		t.Fatalf("unexpected follow-up %+v", second)
	}
	f.next = Action{Kind: "done", Text: "Finished"}
	f.must(t, request{Ticket: second.Ticket}, "done")
	if f.sent != 2 || len(f.actions) != 1 {
		t.Fatal("wrong number of calls")
	}
}

func TestWindowChangesBlockInput(t *testing.T) {
	f := setupFixture()
	s := f.must(t, visual(), "share")
	a := f.must(t, request{Ticket: s.Ticket}, "approve")
	f.pixels = []byte("different")
	f.reject(t, a.Ticket)
	if len(f.actions) != 0 {
		t.Fatal("acted on stale image")
	}
	f.window.App = "PwSh.exe"
	if _, err := f.run(context.Background(), "start", visual()); err == nil {
		t.Fatal("terminal captured")
	}
}
func TestImageChangeDetection(t *testing.T) {
	canvas := image.NewGray(image.Rect(0, 0, 100, 100))
	encode := func() []byte {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, canvas, nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	original := encode()
	canvas.Set(0, 0, color.White)
	if changed(original, encode()) {
		t.Fatal("overreacted to tiny update")
	}
	for i := range canvas.Pix {
		canvas.Pix[i] = 255
	}
	if !changed(original, encode()) {
		t.Fatal("missed page change")
	}
}
func TestGuideAndBackground(t *testing.T) {
	f := setupFixture()
	f.must(t, request{ID: "editor", Mode: "guide", Goal: "click 40 50"}, "done")
	f.must(t, request{ID: "editor", Mode: "guide", Goal: "press enter"}, "done")
	if len(f.actions) != 1 || f.actions[0] != "editor guide click" {
		t.Fatal("invalid guide")
	}
	if _, err := f.run(context.Background(), "start", request{ID: "editor", Mode: "background", Goal: "press ctrl+c"}); err == nil {
		t.Fatal("shortcut posted")
	}
	r := f.must(t, request{ID: "editor", Mode: "background", Goal: "scroll up"}, "approve")
	f.must(t, request{Ticket: r.Ticket}, "done")
	if f.actions[1] != "editor background scroll" {
		t.Error(f.actions)
	}
}
func TestStopDuringProviderCall(t *testing.T) {
	f := setupFixture()
	started := make(chan struct{})
	ended := make(chan error, 1)
	f.fx.plan = func(ctx context.Context, _ Provider, _ string, _ []byte, _ []Action) (Action, error) {
		close(started)
		<-ctx.Done()
		return Action{}, ctx.Err()
	}
	s := f.must(t, visual(), "share")
	go func() { _, err := f.run(context.Background(), "advance", request{Ticket: s.Ticket}); ended <- err }()
	<-started
	f.reject(t, s.Ticket)
	f.stop()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("did not cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked")
	}
	if len(f.actions) > 0 || f.pending != nil {
		t.Fatal("resurrected cancelled plan")
	}
}

func TestLoopbackAuthentication(t *testing.T) {
	s := service{host: "127.0.0.1:9999", token: secret()}
	handler := s.handler()
	for _, tc := range []struct {
		origin, token, host, body string
		code                      int
	}{
		{"http://" + s.host, s.token, s.host, "{}", 200},
		{"https://untrusted.example", s.token, s.host, "{}", 403},
		{"http://" + s.host, "", s.host, "{}", 403},
		{"http://" + s.host, s.token, "untrusted.example", "{}", 403},
		{"http://" + s.host, s.token, s.host, "{}{}", 400},
		{"http://" + s.host, s.token, s.host, strings.Repeat(" ", 40000), 400},
	} {
		req := httptest.NewRequest("POST", "http://"+tc.host+"/api/status", strings.NewReader(tc.body))
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-OpenDive", tc.token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Errorf("wanted %d, got %d", tc.code, rec.Code)
		}
	}
	r := httptest.NewRecorder()
	handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "http://"+s.host+"/", nil))
	if r.Code != 200 || !strings.Contains(r.Body.String(), "<title>OpenDive") || strings.Contains(r.Body.String(), s.token) {
		t.Fatal("invalid desktop response")
	}
}
func TestFailedCaptureNeverCallsProvider(t *testing.T) {
	f := setupFixture()
	f.fx.capture = func(context.Context, string) ([]byte, error) { return nil, errors.New("protected window") }
	if _, err := f.run(context.Background(), "start", visual()); err == nil || f.sent != 0 || f.pending != nil {
		t.Fatal("unexpected fallback")
	}
}

func TestHistoryDoesNotRetainTypedText(t *testing.T) {
	s := service{ctx: t.Context()}
	f := setupFixture()
	s.app.fx = f.fx
	out, job, err := s.taskStep(t.Context(), "start", request{Goal: "TyPe sample line", Mode: "drive", ID: "editor"}, "")
	if err != nil || out.Phase != "approve" || !strings.Contains(out.Label, "sample line") {
		t.Fatal(out, err)
	}
	if strings.Contains(job.Goal+job.Result, "sample line") {
		t.Fatal("review leaked into activity")
	}
	_, job, err = s.taskStep(t.Context(), "advance", request{Ticket: out.Ticket}, "")
	if err != nil || strings.Contains(job.Goal+job.Result, "sample line") {
		t.Fatal("completed task leaked into activity", err)
	}
}
