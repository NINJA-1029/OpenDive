package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBudgetDayAndLastSlot(t *testing.T) {
	root := t.TempDir()
	var b requestBudget
	b.load(root)
	if err := b.configure("limits", ceilings{Daily: 50}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(b.reserve(ctx, "local", false), context.Canceled) {
		t.Fatal("cancelled reservation")
	}
	for i := range 49 {
		if err := b.reserve(t.Context(), "local", i%2 == 0); err != nil {
			t.Fatal(err)
		}
	}
	if b.warning() == "" {
		t.Fatal("missing warning")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := b.reserve(t.Context(), "openai", false)
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, limitReached) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || b.day.Used != 50 || b.counts["local"] != (attempts{Text: 24, Image: 25}) {
		t.Fatal(wins.Load(), b.view())
	}
	var next requestBudget
	next.load(root)
	if !errors.Is(next.reserve(t.Context(), "codex", true), limitReached) {
		t.Fatal("restart bypassed daily limit")
	}
	next.roll(time.Now().AddDate(0, 0, 1))
	if next.day.Used != 0 {
		t.Fatal("no midnight rollover")
	}
	t.Log("49 initial calls, one of 32 concurrent attempts admitted, 50 persisted, restart blocked, next day cleared")
}
func TestBudgetWatchRestart(t *testing.T) {
	var b requestBudget
	if err := b.configure("limits", ceilings{Session: 2, Minute: 1}); err != nil {
		t.Fatal(err)
	}
	s := service{ctx: t.Context()}
	s.stream.info = StreamInfo{ID: "fixture", Active: true, Seq: 1, Captured: time.Now().UnixMilli()}
	s.stream.frame = []byte{1}
	s.app.fx.plan = func(ctx context.Context, p Provider, _ string, _ []byte, _ []Action) (Action, error) {
		if err := b.reserve(ctx, p.Vendor, true); err != nil {
			return Action{}, err
		}
		return Action{}, errors.New("offline")
	}
	for i, want := range []string{"offline", limitReached.message} {
		s.watch.stop()
		s.monitorFrames(t.Context(), uint64(i+1), "fixture", request{Provider: Provider{Vendor: "local"}}, time.Millisecond, 1)
		if s.watch.status().Error != want {
			t.Fatal(s.watch.status())
		}
	}
	b.roll(time.Now().Add(time.Minute))
	if b.session != 1 || len(b.recent) != 0 {
		t.Fatal(b.view())
	}
}

func TestScopedClients(t *testing.T) {
	s := service{ctx: t.Context()}
	s.stream.info = StreamInfo{ID: "w", Title: "Fixture", Active: true, Seq: 1, Captured: time.Now().UnixMilli()}
	s.stream.frame = []byte{1}
	s.app.fx.windows = func() ([]Window, error) { return []Window{{ID: "w", Title: "Fixture"}}, nil }
	makeGrant := func(name string, view, act bool) pairing {
		p, err := s.issueGrant(request{ID: "w", Text: name, Observe: view, Actions: act, Mode: "drive"}, false)
		if err != nil {
			t.Fatal(err)
		}
		return p.(pairing)
	}
	observer := makeGrant("Reader", true, false)
	writer := makeGrant("Writer", false, true)
	call := func(p pairing, tool string) (any, error) {
		result, _, err := s.tool(t.Context(), p.Token, toolCall{"opendive_" + tool, map[string]any{}})
		return result, err
	}
	if _, err := call(writer, "observe"); err == nil {
		t.Fatal("writer saw frame")
	}
	act := func(p pairing) error {
		_, _, err := s.tool(t.Context(), p.Token, toolCall{"opendive_act", map[string]any{"command": "type hello"}})
		return err
	}
	if act(observer) == nil {
		t.Fatal("reader requested input")
	}
	if err := act(writer); err != nil {
		t.Fatal(err)
	}
	if got, err := call(observer, "tasks"); err != nil || len(got.([]taskStatus)) != 0 {
		t.Fatal("mixed results", got, err)
	}
	if s.activity.ticket == "" {
		t.Fatal("review bypassed")
	}
	s.revoke(s.link.grants[writer.Token].ID, false)
	if s.activity.ticket != "" || s.activity.review != nil || s.link.authorized(writer.Token) {
		t.Fatal("revoked work survived")
	}
	if _, err := call(observer, "observe"); err != nil {
		t.Fatal(err)
	}
	s.link.grants[observer.Token].Expires = time.Now().Add(-time.Second)
	s.revoke("", true)
	if s.link.active() {
		t.Fatal("grant survived expiry")
	}
	makeGrant("Another", true, true)
	s.endStream()
	if s.link.active() {
		t.Fatal("grant survived stream change")
	}
}

func TestReportAllowlist(t *testing.T) {
	const marker = "synthetic-sensitive-data"
	s := service{host: "127.0.0.1:8888", token: marker}
	s.stream.info = StreamInfo{Title: marker, Error: marker}
	s.watch.info = watchInfo{Goal: marker, Error: marker, Result: marker}
	s.audio.problem = marker
	s.audio.transcript = marker
	s.assistant.state = voiceStatus{Reply: marker, Vendor: marker}
	s.link.grants = map[string]*grant{marker: {target: request{Provider: Provider{Key: marker, Endpoint: marker}, Instructions: marker}}}
	s.recordHealth("testProvider", errors.New(marker), 1500*time.Millisecond)
	report := s.report(false)
	if strings.Contains(report, marker) || strings.Contains(report, s.host) || !strings.Contains(report, "PROVIDER_FAILED") || !strings.Contains(report, "1–10 s") {
		t.Fatal(report)
	}
	if fallback := s.report(true); !strings.Contains(fallback, "BROWSER_START_FAILED") || strings.Contains(fallback, marker) {
		t.Fatal(fallback)
	}
}

func TestPortableUpdateIsolation(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const tag = "v1.2.3"
	root := t.TempDir()
	exe := filepath.Join(root, "OpenDive.exe")
	if err := os.WriteFile(exe, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	build := func(incomplete bool) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for _, name := range []string{"OpenDive.exe", "README.md", "Go-LICENSE.txt", "SHA256SUMS.txt"} {
			if incomplete && name == "Go-LICENSE.txt" {
				continue
			}
			w, e := z.Create(name)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write([]byte("MZ fixture")); e != nil {
				t.Fatal(e)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	data := build(false)
	sign := func(data []byte) []byte { return ed25519.Sign(key, signedDigest(tag, data)) }
	sig := sign(data)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	partial := build(true)
	other, _, _ := ed25519.GenerateKey(nil)
	for _, tc := range []struct {
		name, folder    string
		ctx             context.Context
		data, signature []byte
		publisher       ed25519.PublicKey
	}{
		{"damaged", root, t.Context(), data[:len(data)-1], sig, pub},
		{"untrusted", root, t.Context(), data, sig, other},
		{"incomplete", root, t.Context(), partial, sign(partial), pub},
		{"interrupted", root, cancelled, data, sig, pub},
		{"unwritable destination", exe, t.Context(), data, sig, pub},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := stageVerified(tc.ctx, tc.folder, tag, tc.data, tc.signature, tc.publisher); err == nil {
				t.Fatal("staged invalid package")
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 1 {
				t.Fatal("staging residue", entries, err)
			}
		})
	}
	if err := stageVerified(t.Context(), root, tag, data, sig, pub); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "OpenDive-"+tag, "OpenDive.exe")); err != nil || string(got) != "MZ fixture" {
		t.Fatal(err)
	}
	if err := stageVerified(t.Context(), root, tag, data, sig, pub); err == nil {
		t.Fatal("existing version replaced")
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != "old" {
		t.Fatal("rollback copy changed")
	}
}

func TestUpdateChannels(t *testing.T) {
	list := []publishedRelease{{Tag: "v1.9.0"}, {Tag: "v1.10.0", Body: "Notes"}, {Tag: "v2.0.0-preview.1", Prerelease: true}, {Tag: "v3.0.0", Draft: true}, {Tag: "../../invalid"}}
	stable := latestRelease(list, false)
	if stable.Latest != "v1.10.0" || stable.Notes != "Notes" || stable.CanStage {
		t.Fatal(stable)
	}
	if got := latestRelease(list, true); got.Latest != "v2.0.0-preview.1" || got.CanStage {
		t.Fatal(got)
	}
	if latestRelease(nil, false).CanStage {
		t.Fatal("missing release enabled install")
	}
}
