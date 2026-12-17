package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web/*
var files embed.FS

type audioState struct {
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
	go func(version int) {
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
	ctx         context.Context
	quit        context.CancelFunc
	host, token string
	app         engine
	audio       audioState
	last        atomic.Int64
	detached    atomic.Bool
}

func (s *service) stop(key bool) {
	active := s.app.stop()
	if (s.audio.halt() || active) && key {
		s.audio.mu.Lock()
		s.audio.stopped = true
		s.audio.mu.Unlock()
	}
}
func (s *service) status() any {
	a := &s.audio
	a.mu.Lock()
	defer a.mu.Unlock()
	v := map[string]any{"listening": a.listening, "transcript": a.transcript, "voiceError": a.problem, "stopped": a.stopped}
	a.transcript, a.problem, a.stopped = "", "", false
	return v
}

func (s *service) dispatch(ctx context.Context, op string, r request) (any, error) {
	switch op {
	case "status":
		s.detached.Store(false)
		return s.status(), nil
	case "detach":
		s.detached.Store(true)
		s.stop(false)
		time.AfterFunc(4*time.Second, func() {
			if s.detached.Load() {
				s.quit()
			}
		})
	case "voice":
		s.audio.start(s.ctx, true, "")
	case "speak":
		if strings.TrimSpace(r.Text) != "" {
			s.audio.start(s.ctx, false, r.Text)
		}
	case "windows":
		wins, err := s.app.fx.windows()
		if wins == nil {
			wins = []Window{}
		}
		return map[string]any{"windows": wins}, err
	case "start", "advance":
		return s.app.run(ctx, op, r)
	case "stop":
		s.stop(false)
	case "quit":
		s.stop(false)
		time.AfterFunc(150*time.Millisecond, s.quit)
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
		var input request
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil || d.Decode(&struct{}{}) != io.EOF {
			w.WriteHeader(400)
			enc.Encode(map[string]string{"error": "invalid or oversized request"})
			return
		}
		s.last.Store(time.Now().Unix())
		out, err := s.dispatch(r.Context(), strings.TrimPrefix(r.URL.Path, "/api/"), input)
		if err != nil {
			w.WriteHeader(400)
			enc.Encode(map[string]string{"error": err.Error()})
			return
		}
		enc.Encode(out)
	})
}

func (s *service) monitor() {
	tick := time.NewTicker(35 * time.Millisecond)
	defer tick.Stop()
	was := false
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-tick.C:
			down := escapeDown()
			if down && !was {
				s.stop(true)
			}
			was = down
			s.app.expire()
			if now.Unix()-s.last.Load() > 100 {
				s.quit()
				return
			}
		}
	}
}

func main() {
	initDesktop()
	sock, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		showError("OpenDive could not start its local interface.")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &service{ctx: ctx, quit: cancel, host: sock.Addr().String(), token: secret()}
	s.app.fx = effects{listWindows, capture, planVision, perform}
	s.last.Store(time.Now().Unix())
	server := http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 20 * time.Second, WriteTimeout: 100 * time.Second, MaxHeaderBytes: 16384}
	go func() { defer cancel(); _ = server.Serve(sock) }()
	if err := openUI("http://" + s.host + "/#" + s.token); err != nil {
		showError("OpenDive could not open a browser. Install Microsoft Edge or set a default browser.")
		cancel()
	}
	go s.monitor()
	go watchTalk(ctx, func() {
		if !s.detached.Load() && time.Now().Unix()-s.last.Load() < 8 {
			s.audio.start(ctx, true, "")
		}
	})
	<-ctx.Done()
	s.stop(false)
	drain, finish := context.WithTimeout(context.Background(), 2*time.Second)
	defer finish()
	_ = server.Shutdown(drain)
}
