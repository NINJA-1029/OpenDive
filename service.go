package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web/*
var files embed.FS

// Dictation, push-to-talk and wake-word workers may briefly overlap while
// changing modes. Their last exit releases callers waiting for a full stop.
type audioWorkers struct {
	mu    sync.Mutex
	count int
	done  chan struct{}
}

func (w *audioWorkers) begin() func() {
	w.mu.Lock()
	if w.count == 0 {
		w.done = make(chan struct{})
	}
	w.count++
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.count--
		if w.count == 0 {
			close(w.done)
			w.done = nil
		}
	}
}

func (w *audioWorkers) pending() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.done
}

type audioState struct {
	workers             audioWorkers
	mu                  sync.Mutex
	cancel              context.CancelFunc
	generation          int
	listening, stopped  bool
	transcript, problem string
}

func (a *audioState) halt() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	active := a.cancel != nil
	if active {
		a.cancel()
	}
	a.generation++
	a.cancel = nil
	a.listening = false
	a.transcript = ""
	a.problem = ""
	return active
}

func (a *audioState) start(ctx context.Context, dictate bool, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	a.generation++
	a.cancel = nil
	if a.listening && dictate {
		a.listening = false
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.listening = dictate
	a.problem = ""
	if dictate {
		a.transcript = ""
	}
	finish := a.workers.begin()
	go func(version int) {
		defer finish()
		defer cancel()
		var value string
		var err error
		if dictate {
			value, err = listen(ctx)
		} else {
			err = speak(ctx, text)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.generation != version {
			return
		}
		a.cancel = nil
		a.listening = false
		if err != nil {
			a.problem = err.Error()
		} else if dictate {
			a.transcript = value
		}
	}(a.generation)
}

type service struct {
	region            atomic.Pointer[regionReview]
	example           demoPair
	reads             readGroup
	islandWorkers     audioWorkers
	askSession        bool
	setup             modelSetup
	revealBar         atomic.Bool
	islandLive        atomic.Bool
	watchWorkers      audioWorkers
	monitorWake       chan struct{}
	barActive         atomic.Int32
	access            *accessControl
	pinned            atomic.Bool
	barWake, barPause bool // protected by startMu
	barMode           string
	health            atomic.Pointer[healthSample]
	barCancel         context.CancelFunc // protected by startMu
	probeCancel       context.CancelFunc // protected by startMu
	trayAvailable     atomic.Bool
	closeToTray       atomic.Bool
	startAtLogin      atomic.Bool
	locked            atomic.Bool
	resident          atomic.Bool // A live tray explicitly owns the session while the console is absent.
	openSettings      atomic.Bool
	resumeHint        atomic.Bool
	saveTray          func(bool, bool) error
	launchUI          func(string) error

	startMu     sync.Mutex
	stopEpoch   atomic.Uint64
	detachTimer *time.Timer
	assistant   companion
	island      islandHost
	raw         effects
	stream      windowStream
	watch       watcher
	hands       ear
	link        connector
	activity    activity
	ctx         context.Context
	quit        context.CancelFunc
	host, token string
	app         engine
	audio       audioState
	last        atomic.Int64
	detached    atomic.Bool
}

func (s *service) stop(key bool) <-chan struct{} {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return s.stopLocked(key)
}

// An acknowledged stop is a barrier for microphone and playback workers.
// Reject starts already queued while this stop was in progress.
func (s *service) stopLocked(key bool) <-chan struct{} {
	defer s.stopEpoch.Add(1)
	s.region.Store(nil)
	if s.access != nil {
		s.access.workspace.clear()
	}
	if s.access != nil && (s.locked.Load() || s.detached.Load() || s.expired(time.Now()) && !s.resident.Load()) {
		g := s.access.current.Load()
		if g == nil || !g.session || s.locked.Load() || !s.resident.Load() || s.ctx.Err() != nil {
			s.access.current.Store(nil)
		}
	}
	if s.barCancel != nil {
		s.barCancel()
		s.barCancel = nil
	}
	if s.probeCancel != nil {
		s.probeCancel()
	}
	done := s.assistant.stop()
	active := done != nil || s.stream.Status().Active
	s.endStream()
	active = s.hands.stop() || active
	active = s.dismiss(false) || active
	if (s.audio.halt() || active) && key {
		s.audio.mu.Lock()
		s.audio.stopped = true
		s.audio.mu.Unlock()
	}
	return done
}

func waitForVoiceStop(ctx context.Context, workers ...<-chan struct{}) error {
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for _, done := range workers {
		if done == nil {
			continue
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			return errors.New("microphone shutdown is still pending")
		}
	}
	return nil
}

func (s *service) status() any {
	a := &s.audio
	a.mu.Lock()
	v := map[string]any{"listening": a.listening, "transcript": a.transcript, "voiceError": a.problem, "stopped": a.stopped}
	a.transcript, a.problem, a.stopped = "", "", false
	a.mu.Unlock()
	v["version"] = installedVersion()
	v["usage"] = usage.view()
	if s.access != nil {
		v["access"] = s.access.read().permissions
		v["paused"] = s.access.paused.Load()
	}
	v["alwaysOnTop"] = s.pinned.Load()
	v["trayAvailable"] = s.trayAvailable.Load()
	v["closeToTray"] = s.closeToTray.Load()
	v["startAtLogin"] = s.startAtLogin.Load()
	v["locked"] = s.locked.Load()
	v["openSettings"] = s.openSettings.Swap(false)
	v["assistant"] = s.assistant.status()
	v["stream"] = s.stream.Status()
	v["watch"] = s.watch.status()
	v["handsfree"] = s.hands.running()
	v["mcp"] = s.link.active()
	v["grants"] = s.link.clients()
	v["tasks"] = s.activity.list("")
	s.activity.mu.Lock()
	v["reviewPending"] = s.activity.ticket != ""
	if s.activity.review != nil {
		v["client"] = s.activity.review
		if len(s.activity.jobs) > 0 {
			owner := s.activity.jobs[0].owner
			s.link.mu.Lock()
			if g := s.link.lookup(owner); g != nil {
				v["clientName"] = g.Name
			}
			s.link.mu.Unlock()
		}
		s.activity.review = nil
	}
	v["pulse"] = s.activity.pulse
	s.activity.pulse = ""
	s.activity.mu.Unlock()
	return v
}

func (s *service) dispatch(ctx context.Context, op string, r request) (any, error) {
	// Take a consistent snapshot across starts, shutdown and controller renewals.
	switch op {
	case "access", "status", "detach", "quit", "tray", "barOptions", "preferences", "savePreferences", "resetPreferences":
		s.startMu.Lock()
		defer s.startMu.Unlock()
	case "speech-settings", "assistant", "voice", "speak", "stream", "handsfree", "watch", "connect", "grant":
		epoch := s.stopEpoch.Load()
		s.startMu.Lock()
		if op == "assistant" && !r.Enabled {
			done := s.assistant.stop()
			s.stopEpoch.Add(1)
			s.startMu.Unlock()
			return struct{}{}, waitForVoiceStop(ctx, done)
		}
		defer s.startMu.Unlock()
		if s.locked.Load() || epoch != s.stopEpoch.Load() || ctx.Err() != nil || s.detached.Load() || s.ctx.Err() != nil || s.expired(time.Now()) {
			return nil, errors.New("reopen the console first")
		}
	}
	if s.locked.Load() {
		switch op {
		case "status", "detach", "quit", "stop":
		default:
			return nil, errors.New("unlock the session first")
		}
	}
	if err := s.authorize(op, r); err != nil {
		return nil, err
	}
	if s.assistant.status().Active {
		switch op {
		case "speech-settings", "voice", "speak", "stream", "handsfree", "start", "watch", "connect", "grant":
			return nil, errors.New("pause the voice assistant first")
		}
	}
	switch op {
	case "snapshot":
		text, err := s.snapshot(ctx)
		return map[string]string{"text": text}, err
	case "scope":
		return s.scope(), nil
	case "access":
		return struct{}{}, s.grantAccess(r)
	case "checkRelease":
		return checkRelease(ctx, r.Enabled)
	case "stageRelease":
		return stageRelease(ctx, r)
	case "report":
		return map[string]string{"report": s.report(false)}, nil
	case "limits", "resetSession", "resetDaily":
		return struct{}{}, usage.configure(op, r.Limits)
	case "speech-settings":
		if s.hands.running() || s.audio.workers.pending() != nil {
			return nil, errors.New("stop voice input and playback first")
		}
		// Release the startup lock before potentially slow OS operations.
		check, cancel := context.WithCancel(ctx)
		s.audio.mu.Lock()
		s.audio.generation++
		version := s.audio.generation
		s.audio.cancel = cancel
		s.audio.mu.Unlock()
		finish := s.audio.workers.begin()
		s.wakeMonitor()
		s.startMu.Unlock()
		defer s.startMu.Lock()
		defer finish()
		defer cancel()
		defer func() {
			s.audio.mu.Lock()
			defer s.audio.mu.Unlock()
			if s.audio.generation == version {
				s.audio.cancel = nil
			}
		}()
		return speechSettings(check, r)
	case "barOptions":
		if s.detached.Load() || s.expired(time.Now()) {
			return nil, errors.New("reopen the console to change the bar")
		}
		switch r.Mode {
		case "", "spoken", "short", "captions":
		default:
			return nil, errors.New("invalid voice reply mode")
		}
		s.pinned.Store(r.AlwaysOnTop)
		s.barWake, s.barPause, s.barMode = r.RequireWake, r.LongPause, r.Mode
		return struct{}{}, nil
	case "preferences", "savePreferences", "resetPreferences":
		if op != "preferences" && (s.detached.Load() || s.expired(time.Now())) {
			return nil, errors.New("reopen the console to change preferences")
		}
		if op == "resetPreferences" {
			if s.access != nil {
				s.access.current.Store(nil)
				s.stopLocked(false)
			}
			s.pinned.Store(false)
			s.barWake, s.barPause, s.barMode = false, false, ""
			if s.probeCancel != nil {
				s.probeCancel()
			}
		}
		return managePreferences(op, savedPreferences{Speed: r.Speed, AutoFloat: r.AutoFloat})
	case "testProvider":
		return s.testProvider(ctx, r.Provider)
	case "bind":
		_ = s.island.bind(r.Text)
	case "tray":
		if !s.trayAvailable.Load() || s.detached.Load() || s.expired(time.Now()) || s.saveTray == nil {
			return nil, errors.New("reopen the Windows console to configure the tray")
		}
		if err := s.saveTray(r.CloseToTray, r.StartAtLogin); err != nil {
			return nil, err
		}
		s.closeToTray.Store(r.CloseToTray)
		s.startAtLogin.Store(r.StartAtLogin)
	case "assistant":
		_ = s.island.bind(r.Text)
		return struct{}{}, s.startAssistant(r)
	case "island":
		if !s.assistant.status().Active {
			return nil, errors.New("start voice first")
		}
		return struct{}{}, s.island.minimize(r.Text)
	case "status":
		if ctx.Err() != nil || s.ctx != nil && s.ctx.Err() != nil {
			return nil, errors.New("reopen the console first")
		}
		if s.detachTimer != nil {
			s.detachTimer.Stop()
			s.detachTimer = nil
		}
		now := time.Now()
		// After system sleep a status request can beat the watchdog tick.
		// Reattach the controller, but never revive an expired capture.
		if !s.resident.Swap(false) && s.expired(now) {
			s.stopLocked(false)
		}
		s.last.Store(now.Unix())
		s.detached.Store(false)
		return s.status(), nil
	case "detach":
		s.detached.Store(true)
		if s.islandLive.Load() && !s.closeToTray.Load() {
			s.stopLocked(true)
			s.resident.Store(true)
			s.revealBar.Store(true)
			break
		}
		if s.trayAvailable.Load() && s.closeToTray.Load() {
			s.resident.Store(true)
			s.stopEpoch.Add(1)
			// Only continuous voice can outlive a deliberate console close.
			if s.probeCancel != nil {
				s.probeCancel()
			}
			s.endStream()
			s.hands.stop()
			s.dismiss(false)
			s.audio.halt()
			break
		}
		s.stopLocked(false)
		if s.detachTimer != nil {
			s.detachTimer.Stop()
		}
		var timer *time.Timer
		timer = time.AfterFunc(4*time.Second, func() {
			s.startMu.Lock()
			defer s.startMu.Unlock()
			if timer == s.detachTimer && s.detached.Load() {
				s.quit()
			}
		})
		s.detachTimer = timer
	case "stream":
		defer s.wakeMonitor()
		s.endStream()
		return struct{}{}, s.stream.startSelected(s.ctx, s.raw, r.ID, r.Text, r.FPS)
	case "unstream":
		s.endStream()
	case "frame":
		return s.frame(r.After), nil
	case "watch":
		return struct{}{}, s.startWatch(r)
	case "unwatch":
		s.watch.stop()
	case "handsfree":
		s.handsFree(r.Enabled)
		s.wakeMonitor()
	case "grant":
		return s.issueGrant(r, false)
	case "revoke":
		if r.ID == "" {
			return nil, errors.New("select a client")
		}
		s.revoke(r.ID, false)
	case "connect":
		return struct{}{}, s.connect(r)
	case "clear":
		s.activity.clear()
	case "dismiss":
		s.dismiss(false)
	case "voice":
		if s.hands.running() || s.assistant.status().Active {
			return nil, errors.New("turn off hands-free listening first")
		}
		s.audio.start(s.ctx, true, "")
		s.wakeMonitor()
	case "speak":
		if strings.TrimSpace(r.Text) != "" {
			s.audio.start(s.ctx, false, r.Text)
			s.wakeMonitor()
		}
	case "windows":
		wins, err := s.app.fx.windows()
		if wins == nil {
			wins = []Window{}
		}
		return map[string]any{"windows": wins}, err
	case "start", "advance", "switch", "steer":
		out, _, err := s.taskStep(ctx, op, r, "")
		return out, err
	case "stop":
		return struct{}{}, waitForVoiceStop(ctx, s.stop(false), s.audio.workers.pending())
	case "quit":
		s.detached.Store(true)
		s.stopLocked(false)
		s.quit()
	default:
		return nil, errors.New("unknown operation")
	}
	return struct{}{}, nil
}

func (s *service) handler() http.Handler {
	root, _ := fs.Sub(files, "web")
	static := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; img-src 'self' data:")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != s.host {
			http.Error(w, "Invalid host", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/client" {
			s.bridge(w, r)
			return
		}
		if r.Method == "GET" && !strings.HasPrefix(r.URL.Path, "/api/") {
			static.ServeHTTP(w, r)
			return
		}
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+s.host ||
			!strings.HasPrefix(r.URL.Path, "/api/") || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-OpenDive")), []byte(s.token)) != 1 {
			http.Error(w, "Invalid session", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		if r.URL.Path == "/api/wav" {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLocalWave))
			if err != nil {
				w.WriteHeader(400)
				enc.Encode(map[string]string{"error": "WAV file too large"})
				return
			}
			transcript, err := transcribeLocal(r.Context(), r.Header.Get("X-Whisper-Endpoint"), data)
			if err != nil {
				w.WriteHeader(400)
				enc.Encode(map[string]string{"error": err.Error()})
				return
			}
			enc.Encode(map[string]string{"text": transcript})
			return
		}
		var input request
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil || d.Decode(&struct{}{}) != io.EOF {
			w.WriteHeader(400)
			enc.Encode(map[string]string{"error": "invalid or oversized request"})
			return
		}
		op := strings.TrimPrefix(r.URL.Path, "/api/")
		var generation *grantSet
		if s.access != nil {
			generation = s.access.current.Load()
		}
		started := time.Now()
		out, err := s.dispatch(r.Context(), op, input)
		if s.access != nil && (op == "frame" || op == "start" || op == "advance" || op == "switch" || op == "steer" || op == "snapshot" || op == "windows") && (generation != s.access.current.Load() || generation != nil && !generation.validAt(time.Now()) || !s.safeScreen()) {
			out = nil
			err = needAccess
		}
		s.recordHealth(op, err, time.Since(started))
		if err != nil {
			w.WriteHeader(400)
			enc.Encode(map[string]string{"error": err.Error()})
			return
		}
		enc.Encode(out)
	})
}

// Background browser timers can run only once per minute. Allow for that,
// but a stale window handle or frame request must never keep capture alive.
func (s *service) expired(now time.Time) bool {
	return now.Unix()-s.last.Load() >= 90
}

func (s *service) expireController(now time.Time) bool {
	if s.resident.Load() || !s.expired(now) {
		return false
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.resident.Load() || !s.expired(now) {
		return false
	}
	s.detached.Store(true)
	s.stopLocked(false)
	if s.trayAvailable.Load() && s.closeToTray.Load() {
		// A crashed controller always releases capture, even in tray mode.
		s.resident.Store(true)
		return false
	}
	s.quit()
	return true
}

// Signals coalesce because consumers re-read current state. Never block a
// recognition callback, the native tray thread, or an action holding a lock.
func notifyChange(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *service) wakeMonitor() { notifyChange(s.monitorWake) }

const activeInterval = 35 * time.Millisecond

func (s *service) monitorInterval() time.Duration {
	if s.barActive.Load() > 0 || s.islandWorkers.pending() != nil || s.assistant.status().Active || s.audio.workers.pending() != nil || s.stream.Status().Active {
		return activeInterval
	}
	s.activity.mu.Lock()
	running := s.activity.running != "" || s.activity.ticket != ""
	s.activity.mu.Unlock()
	if running {
		return activeInterval
	}
	s.startMu.Lock()
	probing := s.probeCancel != nil
	s.startMu.Unlock()
	if probing {
		return activeInterval
	}
	if s.access != nil {
		if g := s.access.current.Load(); g != nil && !g.session {
			return max(0, min(time.Second, time.Until(g.until)))
		}
	}
	return time.Second
}

func (s *service) monitor() {
	// The idle fallback guards against a missing browser heartbeat. Every
	// capture or action start wakes the monitor before the next idle tick.
	tick := time.NewTimer(0)
	defer tick.Stop()
	was := false
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.monitorWake:
		case <-tick.C:
		}
		now := time.Now()
		if s.access != nil {
			if g := s.access.current.Load(); g != nil && !g.validAt(now) {
				s.startMu.Lock()
				if s.access.current.CompareAndSwap(g, nil) {
					s.stopLocked(true)
				}
				s.startMu.Unlock()
			}
		}
		down := escapeDown()
		if down && !was {
			s.stop(true)
		}
		was = down
		s.app.expire()
		s.expireTask()
		s.revoke("", true)
		if !s.stream.Status().Active && (s.link.active() || s.watch.status().Active) {
			s.disconnect()
			s.watch.stop()
		}
		if s.expireController(now) {
			return
		}
		tick.Reset(s.monitorInterval())
	}
}

var standardUser = func() bool { return true }

func main() {
	// The stdio relay only forwards requests to an independently authorized
	// desktop process. Never open a modal dialog on a pipe-only launch.
	stdioRelay := len(os.Args) == 2 && os.Args[1] == "mcp"
	if !stdioRelay && !standardUser() {
		showError("OpenDive requires a standard Windows session. Launch without Run as administrator.")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--diagnostics" {
		showError((&service{}).report(false))
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		if err := runMCP(context.Background(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	release, err := claimInstance()
	if err != nil {
		showError("Cannot start OpenDive. Check the Windows session.")
		return
	}
	if release == nil {
		return
	}
	defer release()
	if dir, err := os.UserConfigDir(); err == nil {
		usage.load(dir)
	} else {
		usage.unavailable = true
	}
	initDesktop()
	sock, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		showError("OpenDive could not start its local interface.")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &service{ctx: ctx, quit: cancel, host: sock.Addr().String(), token: secret()}
	s.askSession = autoSetup == "yes" && len(os.Args) == 1
	s.monitorWake = make(chan struct{}, 1)
	s.launchUI = openUI
	s.saveTray = persistTray
	s.raw = effects{listWindows, capture, planVision, perform}
	if runtime.GOOS == "windows" {
		s.access = &accessControl{check: inspectPrivacy}
		s.raw = s.guardEffects(s.raw)
		if len(os.Args) == 1 || len(os.Args) == 2 && os.Args[1] == "--tray" {
			s.access.restoreIslandAccess()
		}
	}
	s.app.fx = s.raw
	s.app.fx.capture = func(ctx context.Context, id string) ([]byte, error) { return s.stream.Snapshot(ctx, s.raw, id) }
	s.last.Store(time.Now().Unix())
	s.detached.Store(true) // Wait for the console's first authenticated status request.
	server := http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 20 * time.Second, WriteTimeout: 100 * time.Second, MaxHeaderBytes: 16384}
	go func() { defer cancel(); _ = server.Serve(sock) }()
	s.closeToTray.Store(trayPreference())
	s.startAtLogin.Store(trayStartup())
	s.trayAvailable.Store(startTray(s))
	if err := s.launchSurface(runtime.GOOS == "windows", os.Args[1:]); err != nil {
		showError("OpenDive could not open a browser. Install Edge or set a default browser.\n\n" + s.report(true))
		cancel()
	}
	go func() {
		s.island.run(ctx, s)
		if runtime.GOOS == "windows" && ctx.Err() == nil {
			s.stop(true)
			showError("OpenDive could not display the command bar. Please restart OpenDive.")
			cancel()
		}
	}()
	if len(os.Args) == 1 && runtime.GOOS == "windows" {
		s.setup.start(ctx, false)
	}
	go s.monitor()
	if s.access != nil {
		go s.watchPrivacy()
	}
	go watchPushToTalk(ctx, s)
	go watchTalk(ctx, func() {
		epoch := s.stopEpoch.Load()
		s.startMu.Lock()
		defer s.startMu.Unlock()
		if epoch != s.stopEpoch.Load() || ctx.Err() != nil || s.hands.running() || s.assistant.status().Active {
			return
		}
		if s.access.read().Mic && !s.locked.Load() && !s.detached.Load() && time.Now().Unix()-s.last.Load() < 8 {
			s.audio.start(ctx, true, "")
			s.wakeMonitor()
		}
	})
	<-ctx.Done()
	done := s.stop(false)
	drain, finish := context.WithTimeout(context.Background(), 2*time.Second)
	defer finish()
	_ = server.Shutdown(drain)
	_ = waitForVoiceStop(drain, done, s.audio.workers.pending())
}

// A diagnostic is a snapshot of explicitly allowed fields. No request, error
// string, device label or activity entry is ever serialized into this report.
type components struct {
	Build                             uint32
	Input, Output, PowerShell, Speech bool
}

var inspectComponents = func() components { return components{} }

type healthSample struct{ Code, Duration string }

func (s *service) recordHealth(op string, err error, elapsed time.Duration) {
	var code string
	switch op {
	case "voice", "speak", "assistant", "speech-settings", "handsfree":
		code = "AUDIO"
	case "stream", "watch":
		code = "CAPTURE"
	case "testProvider":
		code = "PROVIDER"
	case "start", "advance", "switch", "steer":
		code = "TASK"
	default:
		return
	}
	if err == nil {
		code += "_OK"
	} else if errors.Is(err, context.Canceled) {
		code += "_CANCELLED"
	} else if errors.Is(err, context.DeadlineExceeded) {
		code += "_TIMEOUT"
	} else {
		code += "_FAILED"
	}
	bucket := "under 1 s"
	if elapsed >= 10*time.Second {
		bucket = "10 s or more"
	} else if elapsed >= time.Second {
		bucket = "1–10 s"
	}
	s.health.Store(&healthSample{code, bucket})
}
func (s *service) report(browserFailed bool) string {
	c := inspectComponents()
	code, timing := "NO_SAMPLE", "unavailable"
	if h := s.health.Load(); h != nil {
		code, timing = h.Code, h.Duration
	}
	if browserFailed {
		code, timing = "BROWSER_START_FAILED", "unavailable"
	}
	return fmt.Sprintf("OpenDive %s\nPlatform %s/%s · OS build %d\nInput present %t · output present %t\nPowerShell present %t · speech assembly present %t\nLast operation %s · duration %s\nCapture error %t · Watch error %t", mcpIdentity()["version"], runtime.GOOS, runtime.GOARCH, c.Build, c.Input, c.Output, c.PowerShell, c.Speech, code, timing, s.stream.Status().Error != "", s.watch.status().Error != "")
}
