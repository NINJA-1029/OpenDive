package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// One ledger per running desktop, shared by every provider transport.
var usage requestBudget
var limitReached = &providerProblem{message: "Model limit reached. Local controls are available."}
var ledgerError = &providerProblem{message: "Cannot save usage. Check the OpenDive settings folder."}

type ceilings struct {
	Session int `json:"session"`
	Minute  int `json:"minute"`
	Daily   int `json:"daily"`
}
type dayRecord struct {
	Date   string
	Used   int
	Limits ceilings
}
type attempts struct{ Text, Image int }
type requestBudget struct {
	mu          sync.Mutex
	file        string
	day         dayRecord
	session     int
	recent      []time.Time
	counts      map[string]attempts
	unavailable bool
}

func (b *requestBudget) load(root string) {
	b.file = filepath.Join(root, "OpenDive", "usage.json")
	data, err := os.ReadFile(b.file)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || json.Unmarshal(data, &b.day) != nil || !b.day.Limits.valid() || b.day.Used < 0 || len(b.day.Date) != 10 {
		b.unavailable = true
	}
}
func (l ceilings) valid() bool {
	for _, v := range []int{l.Session, l.Minute, l.Daily} {
		if v < 0 || v > 1000000 {
			return false
		}
	}
	return true
}
func (b *requestBudget) save(d dayRecord) error {
	if b.file != "" {
		dir := filepath.Dir(b.file)
		if os.MkdirAll(dir, 0700) != nil {
			return ledgerError
		}
		f, err := os.CreateTemp(dir, "usage-*.tmp")
		if err != nil {
			return ledgerError
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(d)
		if f.Close() != nil || err != nil || os.Rename(f.Name(), b.file) != nil {
			return ledgerError
		}
	}
	b.day = d
	return nil
}
func (b *requestBudget) roll(now time.Time) {
	date := now.Format(time.DateOnly)
	if date != b.day.Date {
		b.day.Date = date
		b.day.Used = 0
	}
	for len(b.recent) > 0 && !b.recent[0].After(now.Add(-time.Minute)) {
		b.recent = b.recent[1:]
	}
}
func (b *requestBudget) warning() string {
	if b.unavailable {
		return ledgerError.message
	}
	l := b.day.Limits
	warning := ""
	for _, pair := range [][2]int{{b.session, l.Session}, {len(b.recent), l.Minute}, {b.day.Used, l.Daily}} {
		n, cap := pair[0], pair[1]
		if cap == 0 {
			continue
		}
		if n >= cap {
			return limitReached.message
		}
		if n >= cap-max(1, cap/10) {
			warning = "Approaching model limit. Check Settings."
		}
	}
	return warning
}

// Persist before dispatch. A failed or cancelled attempt after reservation
// counts once. Cancellation before reservation consumes no capacity.
func (b *requestBudget) reserve(ctx context.Context, vendor string, image bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	b.roll(now)
	if b.unavailable {
		return ledgerError
	}
	if b.warning() == limitReached.message {
		return limitReached
	}
	d := b.day
	d.Used++
	if err := b.save(d); err != nil {
		return err
	}
	b.session++
	b.recent = append(b.recent, now)
	if b.counts == nil {
		b.counts = make(map[string]attempts)
	}
	n := b.counts[vendor]
	if image {
		n.Image++
	} else {
		n.Text++
	}
	b.counts[vendor] = n
	return nil
}
func (b *requestBudget) view() any {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.roll(now)
	counts := make(map[string]attempts)
	for k, v := range b.counts {
		counts[k] = v
	}
	reset := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	return map[string]any{"limits": b.day.Limits, "session": b.session, "minute": len(b.recent), "daily": b.day.Used, "reset": reset, "providers": counts, "warning": b.warning()}
}
func (b *requestBudget) configure(op string, l ceilings) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.roll(time.Now())
	d := b.day
	switch op {
	case "limits":
		if !l.valid() {
			return errors.New("limits must be whole numbers from 0 to 1000000")
		}
		if b.unavailable {
			return ledgerError
		}
		d.Limits = l
	case "resetSession":
		b.session = 0
		b.counts = nil
		return nil
	case "resetDaily":
		d.Used = 0
	default:
		return errors.New("unknown budget operation")
	}
	if err := b.save(d); err != nil {
		return err
	}
	b.unavailable = false
	return nil
}
