package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// This deliberately excludes free-form strings, provider settings and consent.
// Never serialize a request or an entire settings form to disk.
type savedPreferences struct {
	Speed     string `json:"speed"`
	AutoFloat bool   `json:"autoFloat"`
}

func (p savedPreferences) valid() bool {
	return p.Speed == "fast" || p.Speed == "balanced" || p.Speed == "deliberate"
}

func managePreferences(op string, prefs savedPreferences) (savedPreferences, error) {
	defaults := savedPreferences{Speed: "balanced", AutoFloat: true}
	failure := errors.New("could not access OpenDive preferences. Check your user configuration folder")
	root, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(root) {
		return defaults, failure
	}
	dir := filepath.Join(root, "OpenDive")
	path := filepath.Join(dir, "preferences.json")
	switch op {
	case "preferences":
		file, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return defaults, nil
		}
		if err != nil {
			return defaults, failure
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, 1025))
		if err != nil {
			return defaults, failure
		}
		// Treat corrupted or incompatible settings as absent. Do not reflect
		// arbitrary stored text back to the caller.
		p := defaults
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if len(data) > 1024 || d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF || !p.valid() {
			return defaults, nil
		}
		return p, nil
	case "resetPreferences":
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return defaults, failure
		}
		return defaults, nil
	case "savePreferences":
		if !prefs.valid() {
			return defaults, errors.New("choose Fast, Balanced or Deliberate action speed")
		}
		if os.MkdirAll(dir, 0700) != nil {
			return defaults, failure
		}
		tmp, err := os.CreateTemp(dir, ".preferences-*")
		if err != nil {
			return defaults, failure
		}
		defer os.Remove(tmp.Name())
		writeErr := json.NewEncoder(tmp).Encode(prefs)
		if tmp.Close() != nil || writeErr != nil || os.Rename(tmp.Name(), path) != nil {
			return defaults, failure
		}
		return prefs, nil
	default:
		return defaults, errors.New("unknown preference operation")
	}
}

// Only a synthetic question enters the existing text-only transport. Drop the
// response even on success, and never route a proposed action for execution.
func (s *service) testProvider(parent context.Context, p Provider) (any, error) {
	if err := checkProvider(p); err != nil {
		return nil, err
	}
	s.startMu.Lock()
	if parent.Err() != nil || s.locked.Load() || s.detached.Load() || s.expired(time.Now()) || s.ctx.Err() != nil {
		s.startMu.Unlock()
		return nil, errors.New("reopen the console before testing the connection")
	}
	if s.probeCancel != nil {
		s.startMu.Unlock()
		return nil, errors.New("a connection test is already running")
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	s.probeCancel = cancel
	s.wakeMonitor()
	s.startMu.Unlock()
	defer func() {
		cancel()
		s.startMu.Lock()
		s.probeCancel = nil
		s.startMu.Unlock()
	}()
	task := []byte(`{"question":"Connection test. Reply with OK in the text field."}`)
	var a Action
	var err error
	if p.Vendor == "codex" {
		a, err = codexPlanner(ctx, p.Model, task, nil)
	} else {
		req, e := modelRequest(ctx, p, conversationRules, task, nil)
		if e != nil {
			return nil, e
		}
		a, err = sendModel(ctx, p, req)
	}
	if ctx.Err() != nil {
		return nil, errors.New("connection test cancelled or timed out. Check that the model is running")
	}
	if errors.Is(err, errCodexUnavailable) {
		return nil, errCodexUnavailable
	}
	if err != nil {
		if p.Vendor == "codex" {
			return nil, errCodexFailure
		}
		if p.Vendor == "local" {
			return nil, errors.New("check the local server URL and ensure the selected model is loaded and supports JSON replies")
		}
		if !errors.Is(err, errVisionReply) {
			return nil, err
		}
	}
	if err != nil || a.Kind != "done" || validate(a, true) != nil {
		return nil, errors.New("select a model that supports structured JSON replies")
	}
	return map[string]string{"message": "Connection verified."}, nil
}
