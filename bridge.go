package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Desktop credentials never leave the browser session. The MCP process receives
// its own revocable capability with no approval or settings endpoints.
type pairing struct {
	Host  string `json:"host"`
	Token string `json:"token"`
}
type grantView struct {
	ID, Name, Window, Mode string
	Observe, Actions       bool
	Last, Expires          time.Time
}
type grant struct {
	grantView
	target request
}
type connector struct {
	mu     sync.Mutex
	grants map[string]*grant
	pair   pairing
	file   string
}

func pairingFile() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "OpenDive", "session.json"), nil
}
func (c *connector) lookup(token string) *grant {
	for k, g := range c.grants {
		if token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(k)) == 1 && time.Now().Before(g.Expires) {
			return g
		}
	}
	return nil
}
func (c *connector) authorized(token string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lookup(token) != nil
}
func (c *connector) active() bool { c.mu.Lock(); defer c.mu.Unlock(); return len(c.grants) > 0 }
func (c *connector) clients() []grantView {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := []grantView{}
	for _, g := range c.grants {
		list = append(list, g.grantView)
	}
	slices.SortFunc(list, func(a, b grantView) int { return strings.Compare(a.ID, b.ID) })
	return list
}
func (s *service) disconnect() { s.revoke("", false) }
func (s *service) revoke(id string, expiredOnly bool) {
	c := &s.link
	c.mu.Lock()
	var removed []string
	for key, g := range c.grants {
		if id != "" && g.ID != id || expiredOnly && time.Now().Before(g.Expires) {
			continue
		}
		delete(c.grants, key)
		removed = append(removed, key)
		if key == c.pair.Token {
			var current pairing
			if b, err := os.ReadFile(c.file); err == nil && json.Unmarshal(b, &current) == nil && current == c.pair {
				_ = os.Remove(c.file)
			}
			c.pair = pairing{}
			c.file = ""
		}
	}
	c.mu.Unlock()
	if len(removed) == 0 {
		return
	}
	// taskStep acquires activity before connector. Do not invert those locks.
	a := &s.activity
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running != "" && slices.Contains(removed, a.jobs[0].owner) {
		a.closedLocked("cancelled", "MCP access ended")
		s.app.stop()
	}
	if a.review != nil {
		for _, job := range a.jobs {
			if job.ID == a.review.TaskID && slices.Contains(removed, job.owner) {
				a.review = nil
				break
			}
		}
	}
}
func (s *service) connect(r request) error {
	if !r.Enabled {
		s.disconnect()
		return nil
	}
	// Compatibility with the original single local pairing. The console uses
	// individually issued credentials and never writes them to this file.
	r.Text = "Legacy local pairing"
	r.Actions = true
	r.Observe = true
	_, err := s.issueGrant(r, true)
	return err
}
func (s *service) issueGrant(r request, legacy bool) (any, error) {
	if !slices.Contains(mcpModes, r.Mode) || len(strings.TrimSpace(r.Text)) == 0 || len(r.Text) > 100 || !r.Observe && !r.Actions {
		return nil, errors.New("choose a client label, permission and mode")
	}
	c := &s.link
	c.mu.Lock()
	defer c.mu.Unlock()
	info := s.stream.Status()
	if !info.Active || info.ID != r.ID || s.detached.Load() {
		return nil, errors.New("start streaming the selected window first")
	}
	if len(c.grants) >= 16 || legacy && c.file != "" {
		return nil, errors.New("revoke an existing pairing first")
	}
	p := pairing{Host: s.host, Token: secret()}
	if legacy {
		file, err := pairingFile()
		if err != nil || os.MkdirAll(filepath.Dir(file), 0700) != nil {
			return nil, errors.New("cannot open pairing folder")
		}
		temp, err := os.CreateTemp(filepath.Dir(file), "pair-*.tmp")
		if err != nil {
			return nil, err
		}
		defer os.Remove(temp.Name())
		err = json.NewEncoder(temp).Encode(p)
		if temp.Close() != nil || err != nil || os.Rename(temp.Name(), file) != nil {
			return nil, errors.New("cannot save pairing")
		}
		c.file, c.pair = file, p
	}
	if c.grants == nil {
		c.grants = make(map[string]*grant)
	}
	if !r.Observe {
		r.Provider = Provider{}
		r.Instructions = ""
	}
	c.grants[p.Token] = &grant{grantView: grantView{ID: secret()[:16], Name: r.Text, Window: info.Title, Mode: r.Mode, Observe: r.Observe, Actions: r.Actions, Expires: time.Now().Add(30 * time.Minute)}, target: r}
	return p, nil
}

type toolCall struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}
type toolResponse struct {
	Result any    `json:"result,omitempty"`
	Image  []byte `json:"image,omitempty"`
	Error  string `json:"error,omitempty"`
}

func callDesktop(ctx context.Context, tool string, args map[string]any) (any, []byte, error) {
	noApp := errors.New("open OpenDive, start a window stream and enable MCP access in Live")
	data := []byte(os.Getenv("OPENDIVE_MCP_GRANT"))
	if len(data) == 0 {
		file, err := pairingFile()
		if err != nil {
			return nil, nil, noApp
		}
		data, err = os.ReadFile(file)
		if err != nil {
			return nil, nil, noApp
		}
	}
	var p pairing
	if json.Unmarshal(data, &p) != nil || len(p.Token) != 43 {
		return nil, nil, noApp
	}
	host, port, err := net.SplitHostPort(p.Host)
	if err != nil || host != "127.0.0.1" || number(port) < 1 || number(port) > 65535 {
		return nil, nil, noApp
	}
	body, err := json.Marshal(toolCall{tool, args})
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+p.Host+"/client", bytes.NewReader(body))
	if err != nil {
		return nil, nil, noApp
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 95 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, noApp
	}
	defer resp.Body.Close()
	var result toolResponse
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 12<<20)).Decode(&result) != nil {
		return nil, nil, noApp
	}
	if result.Error != "" {
		return nil, nil, errors.New(result.Error)
	}
	return result.Result, result.Image, nil
}
func (s *service) bridge(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	key, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || !s.link.authorized(key) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		http.Error(w, "Access disabled", 403)
		return
	}
	var input toolCall
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Invalid tool", 400)
		return
	}
	out, img, err := s.tool(r.Context(), key, input)
	result := toolResponse{Result: out, Image: img}
	if err != nil {
		result = toolResponse{Error: err.Error()}
	}
	if (!s.link.authorized(key) || !s.access.read().MCP || s.access != nil && !s.safeScreen()) && input.Tool != "opendive_stop" {
		http.Error(w, "Disconnected", 403)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}
func (s *service) tool(ctx context.Context, key string, input toolCall) (any, []byte, error) {
	if input.Tool != "opendive_stop" && (!s.access.read().MCP || s.access != nil && !s.safeScreen()) {
		return nil, nil, needAccess
	}
	if err := validateMCPTool(input.Tool, input.Args); err != nil {
		return nil, nil, err
	}
	arg := func(name string) string { v, _ := input.Args[name].(string); return v }
	c := &s.link
	c.mu.Lock()
	g := c.lookup(key)
	if g == nil {
		c.mu.Unlock()
		return nil, nil, errors.New("MCP disconnected")
	}
	r := g.target
	switch input.Tool {
	case "opendive_observe":
		if !g.Observe {
			c.mu.Unlock()
			return nil, nil, errors.New("image access is disabled")
		}
	case "opendive_tasks", "opendive_task_status", "opendive_stop":
	default:
		if !g.Actions {
			c.mu.Unlock()
			return nil, nil, errors.New("action requests are disabled")
		}
	}
	g.Last = time.Now()
	requested := arg("mode")
	if requested == "" {
		requested = g.Mode
	}
	if requested != "preview" && requested != r.Mode && !(requested == "guide" && r.Mode != "preview") {
		c.mu.Unlock()
		return nil, nil, errors.New("choose this control mode in OpenDive before connecting")
	}
	if input.Tool == "opendive_set_mode" {
		g.Mode = requested
	}
	c.mu.Unlock()
	r.Mode = requested
	info, frame := s.stream.Latest(0)
	if !info.Active || r.ID != info.ID {
		return nil, nil, errors.New("window stream ended")
	}
	switch input.Tool {
	case "opendive_observe":
		if len(frame) == 0 || time.Now().UnixMilli()-info.Captured > 5500 {
			return nil, nil, errors.New("waiting for a recent frame")
		}
		return map[string]any{"window": info, "mode": r.Mode, "tasks": s.activity.list(key)}, frame, nil
	case "opendive_tasks":
		return s.activity.list(key), nil, nil
	case "opendive_task_status":
		for _, j := range s.activity.list(key) {
			if j.ID == arg("id") {
				return j, nil, nil
			}
		}
		return nil, nil, errors.New("no matching task in this connection")
	case "opendive_stop":
		s.revoke(g.ID, false)
		return map[string]bool{"stopped": true}, nil, nil
	case "opendive_set_mode":
		return map[string]string{"mode": r.Mode}, nil, nil
	case "opendive_act":
		r.Goal = arg("command")
		if _, known := localCommand(r.Goal); !known {
			return nil, nil, errors.New("supply a single supported offline command")
		}
	case "opendive_run_task":
		r.Goal = arg("text")
	case "opendive_decide":
		r.Goal = "Answer this question about the selected window without acting: " + arg("question")
		r.Mode = "preview"
	case "opendive_point":
		r.Goal = "Locate this target and point to it: " + arg("text")
		r.Mode = "guide"
	default:
		return nil, nil, errors.New("unknown tool")
	}
	if a, known := localCommand(r.Goal); known && a.Kind == "open" {
		return nil, nil, errors.New("external tasks are restricted to the selected window")
	}
	_, job, err := s.taskStep(ctx, "start", r, key)
	if err != nil {
		return nil, nil, err
	}
	return job, nil, nil
}
