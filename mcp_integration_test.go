package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the production command line across a real process boundary. On
// Windows the child must communicate over pipes without a console window.
func TestMCPWindowsGUI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	path := os.Getenv("OPENDIVE_TEST_EXE")
	if path == "" {
		path = filepath.Join(t.TempDir(), "OpenDive.exe")
		flags := "-s -w"
		if runtime.GOOS == "windows" {
			flags += " -H=windowsgui"
		}
		build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-ldflags", flags, "-o", path, ".")
		if data, err := build.CombinedOutput(); err != nil {
			t.Fatal(err, string(data))
		}
	}

	base := t.TempDir()
	for _, key := range []string{"LOCALAPPDATA", "XDG_CACHE_HOME", "HOME"} {
		t.Setenv(key, base)
	}
	config, err := pairingFile()
	if err != nil || !strings.HasPrefix(config, base+string(os.PathSeparator)) {
		t.Fatal("pairing file must be isolated", config, err)
	}

	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewGray(image.Rect(0, 0, 24, 24)), nil); err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	app := service{ctx: ctx, token: secret()}
	app.raw = effects{
		windows: func() ([]Window, error) { return []Window{{ID: "sample", App: "notes.exe", Title: "Example"}}, nil },
		capture: func(context.Context, string) ([]byte, error) { return frame.Bytes(), nil },
		act:     func(context.Context, string, string, Action) error { sent.Add(1); return nil },
	}
	app.app.fx = app.raw
	server := httptest.NewUnstartedServer(app.handler())
	app.host = server.Listener.Addr().String()
	server.Start()
	defer server.Close()
	defer app.stop(false)

	// Exercise desktop-only operations with its own identity.
	desktop := func(op string, input request, output any) {
		t.Helper()
		payload, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/"+op, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", server.URL)
		r.Header.Set("X-OpenDive", app.token)
		r.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("desktop %s %s", op, response.Status)
		}
		if output != nil {
			if err := json.NewDecoder(response.Body).Decode(output); err != nil {
				t.Fatal(err)
			}
		}
	}

	proc := exec.CommandContext(ctx, path, "mcp")
	input, err := proc.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := proc.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if proc.ProcessState == nil {
			cancel()
			_ = proc.Wait()
		}
	}()
	if _, err := input.Write([]byte(mcpSmokeInput)); err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReader(output)
	read := func() []byte {
		t.Helper()
		b, e := rd.ReadBytes('\n')
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	var hello bytes.Buffer
	for range 3 {
		hello.Write(read())
	}
	checkMCPTranscript(t, hello.Bytes())

	id := 4
	ticket := ""
	rpc := func(tool string, args map[string]string, wantError bool) (string, string) {
		t.Helper()
		id++
		if args == nil {
			args = map[string]string{}
		}
		msg := map[string]any{"jsonrpc": "2.0", "method": "tools/call", "id": id, "params": map[string]any{"name": "opendive_" + tool, "arguments": args}}
		if err := json.NewEncoder(input).Encode(msg); err != nil {
			t.Fatal(err)
		}
		raw := read()
		if bytes.Contains(raw, []byte(app.token)) || ticket != "" && bytes.Contains(raw, []byte(ticket)) || bytes.Contains(raw, []byte("ticket")) {
			t.Fatal("desktop approval secret leaked")
		}
		var packet struct {
			ID     int
			Result struct {
				IsError bool
				Content []struct{ Type, Text, Data, MimeType string }
			}
		}
		if err := json.Unmarshal(raw, &packet); err != nil {
			t.Fatal(err)
		}
		parts := packet.Result.Content
		if packet.ID != id || packet.Result.IsError != wantError || len(parts) == 0 || parts[0].Type != "text" {
			t.Fatalf("unexpected %s result %s", tool, raw)
		}
		image := ""
		if len(parts) > 1 {
			if wantError || parts[1].Type != "image" || parts[1].MimeType != "image/jpeg" {
				t.Fatal("unexpected image")
			}
			image = parts[1].Data
		}
		return parts[0].Text, image
	}
	rpc("observe", nil, true)
	desktop("status", request{}, nil)
	desktop("stream", request{ID: "sample", FPS: 2}, nil)
	desktop("connect", request{Enabled: true, ID: "sample", Mode: "drive"}, nil)
	deadline := time.Now().Add(2 * time.Second)
	for app.stream.Status().Seq == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	_, data := rpc("observe", nil, false)
	if data != base64.StdEncoding.EncodeToString(frame.Bytes()) {
		t.Fatal("wrong observed window frame")
	}
	rpc("set_mode", map[string]string{"mode": "background"}, true)
	rpc("act", map[string]string{"command": "open notepad"}, true)
	job, _ := rpc("act", map[string]string{"command": "type Hello", "mode": "drive"}, false)
	var task taskStatus
	if json.Unmarshal([]byte(job), &task) != nil || task.ID == "" || task.State != "approve" || sent.Load() != 0 {
		t.Fatal("expected pending review", job)
	}
	var status struct{ Client *incoming }
	desktop("status", request{}, &status)
	if status.Client == nil || status.Client.Review.Ticket == "" {
		t.Fatal("missing local review")
	}
	ticket = status.Client.Review.Ticket
	if strings.Contains(job, ticket) {
		t.Fatal("approval token exposed to client")
	}
	rpc("tasks", nil, false)
	rpc("task_status", map[string]string{"id": task.ID}, false)
	desktop("advance", request{Ticket: ticket}, nil)
	after, _ := rpc("task_status", map[string]string{"id": task.ID}, false)
	if json.Unmarshal([]byte(after), &task) != nil || task.State != "done" || sent.Load() != 1 {
		t.Fatal("approval failed", after)
	}
	desktop("connect", request{Enabled: false}, nil)
	rpc("observe", nil, true)
	rpc("tasks", nil, true)
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatal("pairing credential survived revocation")
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatal(err)
	}
}
