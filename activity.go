package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

type taskStatus struct {
	ID     string `json:"id"`
	Goal   string `json:"goal"`
	Mode   string `json:"mode"`
	State  string `json:"state"`
	Result string `json:"result"`
	MS     int64  `json:"ms"`
	Source string `json:"source"`
	owner  string
	start  time.Time
}

type incoming struct {
	Goal   string `json:"goal"`
	ID     string `json:"id"`
	Mode   string `json:"mode"`
	Vendor string `json:"vendor"`
	TaskID string `json:"taskId"`
	Review reply  `json:"review"`
}

type activity struct {
	mu       sync.Mutex
	jobs     []taskStatus
	review   *incoming
	running  string
	ticket   string
	deadline time.Time
	cancel   context.CancelFunc
	pulse    string
}

// Keep literal typing in the active review only. Activity is also returned
// to paired clients for their own tasks, including while a step is pending.
func historyText(text string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "type ") {
		return "Type text (hidden)"
	}
	return text
}

func (a *activity) closedLocked(state, detail string) {
	if a.cancel != nil {
		a.cancel()
	}
	if len(a.jobs) > 0 && a.jobs[0].ID == a.running {
		j := &a.jobs[0]
		j.State = state
		j.Result = historyText(detail)
		j.MS = time.Since(j.start).Milliseconds()
	}
	a.cancel = nil
	a.review = nil
	a.running = ""
	a.ticket = ""
}
func (s *service) dismiss(onlyClient bool) bool {
	a := &s.activity
	a.mu.Lock()
	defer a.mu.Unlock()
	if onlyClient && (a.running == "" || a.jobs[0].owner == "") {
		return false
	}
	a.closedLocked("cancelled", "Cancelled")
	return s.app.stop()
}
func (s *service) expireTask() {
	a := &s.activity
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ticket != "" && time.Now().After(a.deadline) {
		a.closedLocked("expired", "Review expired")
		s.app.stop()
	}
}
func (a *activity) list(owner string) []taskStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	jobs := make([]taskStatus, 0, len(a.jobs))
	for _, j := range a.jobs {
		if owner == "" || j.owner == owner {
			jobs = append(jobs, j)
		}
	}
	return jobs
}
func (a *activity) clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running != "" {
		a.jobs = []taskStatus{a.jobs[0]}
	} else {
		a.jobs = nil
	}
}
func (s *service) taskStep(ctx context.Context, op string, r request, owner string) (reply, taskStatus, error) {
	return s.reviewStep(ctx, op, r, owner, nil)
}

// The embedded island has no dashboard heartbeat. Only its native bridge
// supplies a stop generation. HTTP and MCP still require an attached console.
func (s *service) reviewStep(ctx context.Context, op string, r request, owner string, epoch *uint64) (reply, taskStatus, error) {
	var empty taskStatus
	a := &s.activity
	// Serialize admission with Stop. Release startMu before any backend work.
	if epoch != nil {
		s.startMu.Lock()
	}
	a.mu.Lock()
	if epoch != nil {
		s.startMu.Unlock()
	}
	if epoch != nil && (ctx.Err() != nil || *epoch != s.stopEpoch.Load() || owner != "" || s.access == nil || s.access.paused.Load()) {
		a.mu.Unlock()
		return reply{}, empty, errors.New("island session ended")
	}
	if s.locked.Load() || (s.detached.Load() && (epoch == nil || !s.resident.Load())) {
		a.mu.Unlock()
		return reply{}, empty, errors.New("unlock and reopen the console first")
	}
	if op == "start" && a.running == "" {
		a.review = nil
	}
	if op == "start" {
		if s.assistant.status().Active {
			a.mu.Unlock()
			return reply{}, empty, errors.New("pause the voice assistant first")
		}
		if a.running != "" {
			a.mu.Unlock()
			return reply{}, empty, errors.New("finish or cancel the current review first")
		}
		if len(r.Instructions) > 4800 || len(r.Goal) > 6000 || strings.TrimSpace(r.Goal) == "" {
			a.mu.Unlock()
			return reply{}, empty, errors.New("check request and instructions length")
		}
		if owner != "" && !s.link.authorized(owner) {
			a.mu.Unlock()
			return reply{}, empty, errors.New("MCP access ended")
		}
		src := "desktop"
		if owner != "" {
			src = "mcp"
		}
		a.running = secret()[:16]
		a.jobs = append([]taskStatus{{ID: a.running, Goal: historyText(r.Goal), Mode: r.Mode, Source: src, owner: owner, start: time.Now()}}, a.jobs...)
		if len(a.jobs) > 60 {
			a.jobs = a.jobs[:60]
		}
	} else {
		if a.running == "" || r.Ticket == "" || r.Ticket != a.ticket {
			a.mu.Unlock()
			return reply{}, empty, errors.New("this step is no longer pending")
		}
		j := &a.jobs[0]
		if j.owner != "" && (op != "advance" || !s.link.authorized(j.owner)) {
			a.mu.Unlock()
			return reply{}, empty, errors.New("external task cannot be redirected")
		}
		if op == "steer" {
			j.Goal = historyText(r.Goal)
		}
	}
	a.ticket = ""
	current := a.running
	a.jobs[0].State = "working"
	child, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.mu.Unlock()
	defer cancel()
	s.wakeMonitor()
	out, err := s.app.run(child, op, r)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running != current {
		return reply{}, empty, errors.New("task stopped")
	}
	if err != nil {
		a.closedLocked("error", err.Error())
		s.app.stop()
		return reply{}, empty, err
	}
	j := &a.jobs[0]
	j.MS = time.Since(j.start).Milliseconds()
	j.Result = historyText(out.Label)
	j.State = out.Phase
	if out.Phase == "done" {
		a.closedLocked("done", out.Label)
	} else {
		a.deadline = time.Now().Add(3 * time.Minute)
		a.ticket = out.Ticket
		a.cancel = nil
	}
	if owner != "" {
		a.review = &incoming{Goal: r.Goal, ID: r.ID, Mode: r.Mode, Vendor: r.Provider.Vendor, TaskID: current, Review: out}
	}
	return out, *j, nil
}
