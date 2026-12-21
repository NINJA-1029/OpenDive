package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutomaticSetupLoopback(t *testing.T) {
	if os.Getenv("OPENDIVE_TEST_SETUP") != "yes" {
		t.Skip("requires exclusive loopback test port and automatic setup flags")
	}
	if autoSetup != "yes" || bundledWhisper != "yes" {
		t.Fatal("automatic setup flags missing")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	l, err := net.Listen("tcp4", "127.0.0.1:11434")
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var present atomic.Bool
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			if present.Load() {
				fmt.Fprint(w, `{"models":[{"name":"qwen3-vl:2b-instruct"}]}`)
			} else {
				fmt.Fprint(w, `{"models":[]}`)
			}
		case "/api/pull":
			var input struct {
				Model  string
				Stream bool
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != qwenModel || !input.Stream {
				t.Error("invalid pull request")
			}
			count.Add(1)
			fmt.Fprintln(w, `{"status":"pulling","total":500000000,"completed":250000000}`)
			w.(http.Flusher).Flush()
			present.Store(true)
			fmt.Fprintln(w, `{"status":"success"}`)
		default:
			t.Error("unexpected route")
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	run := func() setupView {
		var a modelSetup
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		a.start(ctx, false)
		for a.snapshot().Running && ctx.Err() == nil {
			time.Sleep(5 * time.Millisecond)
		}
		return a.snapshot()
	}
	if v := run(); v.Label != "Qwen ready" {
		t.Fatal(v)
	}
	if v := run(); v.Retry || v.Running || count.Load() != 1 {
		t.Fatal(v, count.Load())
	}
	present.Store(false)
	if v := run(); !v.Retry || count.Load() != 1 {
		t.Fatal("unexpected redownload", v)
	}
}
