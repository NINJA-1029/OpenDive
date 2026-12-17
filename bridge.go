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
type connector struct {
	mu     sync.Mutex
	pair   pairing
	target request
	mode   string
	file   string
}

func pairingFile() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "OpenDive", "session.json"), nil
}
func (c *connector) authorized(token string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(c.pair.Token)) == 1
}
func (c *connector) active() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pair.Token != ""
}
func (s *service) disconnect() {
	c := &s.link
	c.mu.Lock()
	if c.file != "" {
		var current pairing
		if b, err := os.ReadFile(c.file); err == nil && json.Unmarshal(b, &current) == nil && current == c.pair {
			_ = os.Remove(c.file)
		}
	}
	c.pair = pairing{}
	c.file = ""
	c.target = request{}
	c.mode = ""
	c.mu.Unlock()
	s.dismiss(true)
}
func (s *service) connect(r request) error {
	s.disconnect()
	if !r.Enabled {
		return nil
	}
	switch r.Mode {
	case "preview", "guide", "drive", "background":
	default:
		return errors.New("choose an MCP mode")
	}
	file, err := pairingFile()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	c := &s.link
	c.mu.Lock()
	defer c.mu.Unlock()
	info := s.stream.Status()
	if !info.Active || info.ID != r.ID || s.detached.Load() {
		return errors.New("start streaming the selected window first")
	}
	p := pairing{Host: s.host, Token: secret()}
	b, _ := json.Marshal(p)
	temp, err := os.CreateTemp(filepath.Dir(file), "pair-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(b)
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(temp.Name(), file); err != nil {
		return err
	}
	c.pair = p
	c.file = file
	c.target = r
	c.mode = r.Mode
	return nil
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
	file, err := pairingFile()
	if err != nil {
		return nil, nil, noApp
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, noApp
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
	if !s.link.authorized(key) && input.Tool != "opendive_stop" {
		http.Error(w, "Disconnected", 403)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}
func (s *service) tool(ctx context.Context, key string, input toolCall) (any, []byte, error) {
	if err := validateMCPTool(input.Tool, input.Args); err != nil {
		return nil, nil, err
	}
	arg := func(name string) string { v, _ := input.Args[name].(string); return v }
	c := &s.link
	c.mu.Lock()
	if key == "" || key != c.pair.Token {
		c.mu.Unlock()
		return nil, nil, errors.New("MCP disconnected")
	}
	r := c.target
	requested := arg("mode")
	if requested == "" {
		requested = c.mode
	}
	if requested != "preview" && requested != "guide" && requested != r.Mode {
		c.mu.Unlock()
		return nil, nil, errors.New("choose this control mode in OpenDive before connecting")
	}
	if input.Tool == "opendive_set_mode" {
		c.mode = requested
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
		s.stop(true)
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
