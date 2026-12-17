package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const mcpSmokeInput = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"1"},"capabilities":{}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":"discovery","method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"ping"}
`

func checkMCPTranscript(t *testing.T, data []byte) {
	t.Helper()
	var init, tools, pong struct {
		Version string         `json:"jsonrpc"`
		ID      any            `json:"id"`
		Result  map[string]any `json:"result"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	for _, packet := range []any{&init, &tools, &pong} {
		if err := d.Decode(packet); err != nil {
			t.Fatal(err, string(data))
		}
	}
	if d.Decode(&struct{}{}) != io.EOF {
		t.Fatal("unexpected output on stdout")
	}
	if init.Version != "2.0" || init.Result["protocolVersion"] != "2025-11-25" || pong.Result == nil || pong.ID != float64(3) {
		t.Fatal(string(data))
	}
	set, ok := tools.Result["tools"].([]any)
	if !ok || tools.ID != "discovery" || len(set) != 9 {
		t.Fatal(string(data))
	}
	for i, tool := range set {
		obj := tool.(map[string]any)
		if obj["name"] != mcpCatalog[i].name || obj["inputSchema"] == nil {
			t.Fatal("incomplete tool definition")
		}
	}
}
func TestMCPStdio(t *testing.T) {
	var stdout bytes.Buffer
	if err := mcpStdio(t.Context(), strings.NewReader(mcpSmokeInput), &stdout, nil); err != nil {
		t.Fatal(err)
	}
	checkMCPTranscript(t, stdout.Bytes())
}

func TestMCPToolValidation(t *testing.T) {
	for _, tool := range mcpCatalog {
		args := map[string]any{}
		if tool.required != "" {
			if validateMCPTool(tool.name, args) == nil {
				t.Fatal("required argument omitted", tool.name)
			}
			args[tool.required] = "test"
		}
		if tool.optionalMode || tool.required == "mode" {
			args["mode"] = "preview"
		}
		if err := validateMCPTool(tool.name, args); err != nil {
			t.Fatal(tool.name, err)
		}
		args["ticket"] = "unauthorized"
		if validateMCPTool(tool.name, args) == nil {
			t.Fatal("accepted injected approval", tool.name)
		}
	}
	if validateMCPTool("opendive_set_mode", map[string]any{"mode": "auto"}) == nil {
		t.Fatal("unknown mode")
	}
	if validateMCPTool("opendive_act", map[string]any{"command": "click 1 1\npress enter"}) == nil {
		t.Fatal("multi-step action")
	}
	if validateMCPTool("opendive_approve", nil) == nil {
		t.Fatal("unknown tool")
	}
}
func TestMCPImagesAndErrors(t *testing.T) {
	fake := func(_ context.Context, name string, args map[string]any) (any, []byte, error) {
		if name != "opendive_observe" {
			return nil, []byte("secret"), errors.New("sharing disabled")
		}
		return map[string]any{"mode": "preview"}, []byte{0xff, 0xd8, 0xff}, nil
	}
	for _, tc := range []struct{ request, expected string }{
		{`{"jsonrpc":"2.0","id":"obs","method":"tools/call","params":{"name":"opendive_observe"}}`, `"data":"/9j/"`},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"opendive_tasks"}}`, `"isError":true`},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"opendive_act","arguments":{"mode":"bogus"}}}`, `"isError":true`},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"opendive_approve"}}`, `"code":-32602`},
		{`{"jsonrpc":"2.0","id":1,"method":"unknown"}`, `"code":-32601`},
		{`{"jsonrpc":"2.0","id":[],"method":"tools/list"}`, `"code":-32600`},
		{`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2099-01-01"}}}`, `"code":-32022`},
		{`{bad`, `"code":-32700`},
	} {
		var out bytes.Buffer
		if err := mcpStdio(t.Context(), strings.NewReader(tc.request+"\n"), &out, fake); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), tc.expected) || strings.Contains(out.String(), "c2VjcmV0") {
			t.Errorf("%s returned %s", tc.request, out.String())
		}
	}
}

func TestMCPStdioCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	in, w := io.Pipe()
	defer in.Close()
	started := make(chan struct{})
	cancelled := make(chan struct{})
	fake := func(ctx context.Context, _ string, _ map[string]any) (any, []byte, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return nil, nil, ctx.Err()
	}
	done := make(chan error, 1)
	var out bytes.Buffer
	go func() { done <- mcpStdio(ctx, in, &out, fake) }()
	io.WriteString(w, `{"jsonrpc":"2.0","method":"tools/call","id":42,"params":{"name":"opendive_observe"}}
`)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request never started")
	}
	io.WriteString(w, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":42}}
{"jsonrpc":"2.0","method":"ping","id":43}
`)
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("cancellation not propagated")
	}
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":43`) || strings.Contains(out.String(), `"id":42`) {
		t.Fatal("unexpected response", out.String())
	}
}

func TestMCPHTTP(t *testing.T) {
	const host = "127.0.0.1:8766"
	const token = "abcdefghijklmno0123456789pqrstuvwxyz"
	for _, addr := range []string{"0.0.0.0:8766", "localhost:8766", "127.0.0.1:0", "10.0.0.1:8766", "[::]:8766"} {
		if mcpHTTPConfig(addr, token) == nil {
			t.Error("accepted address", addr)
		}
	}
	if mcpHTTPConfig(host, token) != nil || mcpHTTPConfig(host, "short") == nil {
		t.Fatal("HTTP configuration")
	}
	calls := 0
	handler := mcpHTTP(host, token, func(_ context.Context, _ string, _ map[string]any) (any, []byte, error) {
		calls++
		return map[string]any{"ok": true}, nil, nil
	})
	const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	do := func(method, params string, expected int, alter func(*http.Request)) string {
		t.Helper()
		request := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params + `}}`
		if method == "notifications/initialized" {
			request = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
		}
		r := httptest.NewRequest("POST", "http://"+host+"/mcp", strings.NewReader(request))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		if strings.Contains(params, meta) {
			r.Header.Set("MCP-Protocol-Version", mcpCurrent)
			r.Header.Set("Mcp-Method", method)
			if method == "tools/call" {
				r.Header.Set("Mcp-Name", "opendive_tasks")
			}
		}
		if alter != nil {
			alter(r)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("expected %d, got %d %s", expected, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if !strings.Contains(do("server/discover", meta, 200, nil), `"supportedVersions"`) {
		t.Fatal("missing discovery")
	}
	do("notifications/initialized", "", 202, nil)
	do("tools/list", "", 200, nil)
	do("ping", "", 401, func(r *http.Request) { r.Header.Del("Authorization") })
	do("ping", "", 403, func(r *http.Request) { r.Header.Set("Origin", "https://unrelated.example") })
	do("ping", "", 403, func(r *http.Request) { r.Host = "unrelated.example" })
	do("ping", "", 405, func(r *http.Request) { r.Method = "GET" })
	do("unknown", meta, 404, nil)
	const call = meta + `,"name":"opendive_tasks"`
	do("tools/call", call, 200, nil)
	if !strings.Contains(do("tools/call", call, 400, func(r *http.Request) { r.Header.Set("Mcp-Name", "opendive_stop") }), "-32020") {
		t.Fatal("wrong mismatch code")
	}
	do("tools/call", call, 400, func(r *http.Request) { r.Header.Del("Mcp-Method") })
	do("tools/call", call, 400, func(r *http.Request) { r.Header.Del("MCP-Protocol-Version") })
	if calls != 1 {
		t.Fatal("unexpected desktop calls", calls)
	}
}
