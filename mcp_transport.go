package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

func runMCP(ctx context.Context, args []string) error {
	switch {
	case len(args) == 0:
		return mcpStdio(ctx, os.Stdin, os.Stdout, callDesktop)
	case len(args) == 2 && args[0] == "--http":
		addr, token := args[1], os.Getenv("OPENDIVE_MCP_TOKEN")
		if err := mcpHTTPConfig(addr, token); err != nil {
			return err
		}
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			return err
		}
		srv := http.Server{Handler: mcpHTTP(addr, token, callDesktop), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
		done := context.AfterFunc(ctx, func() { _ = srv.Close() })
		defer done()
		if err := srv.Serve(ln); err != http.ErrServerClosed {
			return err
		}
		return nil
	default:
		return errors.New("usage: OpenDive.exe mcp [--http 127.0.0.1:8766]")
	}
}

// Keep input responsive to cancellation and ping while tool calls await the desktop.
// The event loop alone owns the request table and writes complete JSON lines.
func mcpStdio(parent context.Context, in io.Reader, out io.Writer, call mcpCall) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	type frame struct {
		line []byte
		err  error
	}
	input := make(chan frame)
	go func() {
		defer close(input)
		s := bufio.NewScanner(in)
		s.Buffer(make([]byte, 4096), mcpLimit)
		for s.Scan() {
			select {
			case input <- frame{line: slices.Clone(s.Bytes())}:
			case <-ctx.Done():
				return
			}
		}
		if err := s.Err(); err != nil {
			select {
			case input <- frame{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	type answer struct {
		id       any
		response *mcpResponse
	}
	completed := make(chan answer)
	type flight struct {
		ctx    context.Context
		cancel context.CancelFunc
	}
	active := make(map[any]flight)
	enc := json.NewEncoder(out)
	for input != nil || len(active) > 0 {
		var response *mcpResponse
		select {
		case <-ctx.Done():
			return nil
		case result := <-completed:
			pending := active[result.id]
			if pending.ctx.Err() == nil {
				response = result.response
			}
			pending.cancel()
			delete(active, result.id)
		case f, ok := <-input:
			if !ok {
				input = nil
				// EOF ends the session. Give quick outstanding queries time to flush.
				if len(active) > 0 {
					timer := time.AfterFunc(500*time.Millisecond, cancel)
					defer timer.Stop()
				}
				continue
			}
			if f.err != nil {
				return f.err
			}
			m, problem := decodeMCP(f.line)
			if problem != nil {
				response = problem
				break
			}
			if m.id == nil {
				if m.method == "notifications/cancelled" {
					id := m.params["requestId"]
					if mcpID(id) && active[id].cancel != nil {
						active[id].cancel()
					}
				}
				continue
			}
			if active[m.id].cancel != nil {
				response = m.fail(-32600, "Duplicate request ID")
				break
			}
			if m.method != "tools/call" {
				response = m.process(ctx, call)
				break
			}
			if len(active) >= 16 {
				response = m.fail(-32603, "Too many pending requests")
				break
			}
			task, stop := context.WithCancel(ctx)
			active[m.id] = flight{task, stop}
			go func() {
				result := answer{m.id, m.process(task, call)}
				select {
				case completed <- result:
				case <-ctx.Done():
				}
			}()
		}
		if response != nil {
			if err := enc.Encode(response); err != nil {
				return err
			}
		}
	}
	return nil
}

func mcpHTTPConfig(addr, token string) error {
	host, port, err := net.SplitHostPort(addr)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || host != "127.0.0.1" || e != nil || n == 0 || port != strconv.Itoa(int(n)) {
		return errors.New("MCP HTTP requires 127.0.0.1 and an explicit TCP port")
	}
	distinct := map[rune]bool{}
	for _, v := range token {
		if v < 33 || v > 126 {
			return errors.New("OPENDIVE_MCP_TOKEN must contain only visible ASCII characters")
		}
		distinct[v] = true
	}
	if len(token) < 32 || len(token) > 512 || len(distinct) < 8 {
		return errors.New("set OPENDIVE_MCP_TOKEN to a random 32–512 character secret")
	}
	return nil
}

func (m mcpMessage) checkHeaders(h http.Header) *mcpResponse {
	version := h.Get("Mcp-Protocol-Version")
	method := h.Get("Mcp-Method")
	name := h.Get("Mcp-Name")
	expected := ""
	strict := version == mcpCurrent || m.version == mcpCurrent
	invalid := m.fail(-32020, "MCP headers and body do not agree")
	for _, key := range []string{"Mcp-Protocol-Version", "Mcp-Method", "Mcp-Name"} {
		if len(h.Values(key)) > 1 {
			return invalid
		}
	}
	if version != "" && !slices.Contains(mcpVersions, version) {
		return m.unsupported(version)
	}
	if (strict || m.version != "") && m.version != version {
		return invalid
	}
	if (strict || method != "") && m.method != method {
		return invalid
	}
	switch m.method {
	case "tools/call", "prompts/get":
		expected, _ = m.params["name"].(string)
	case "resources/read":
		expected, _ = m.params["uri"].(string)
	}
	if strings.HasPrefix(name, "=?base64?") && strings.HasSuffix(name, "?=") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "=?base64?"), "?="))
		if err != nil {
			return invalid
		}
		name = string(raw)
	}
	if (strict || name != "") && name != expected {
		return invalid
	}
	return nil
}

// MCP's Streamable HTTP binding allows a single JSON reply for every request.
// Cancellation is propagated by the request context on client disconnect.
func mcpHTTP(host, token string, call mcpCall) http.Handler {
	secret := []byte("Bearer " + token)
	slots := make(chan struct{}, 16)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		origins := r.Header.Values("Origin")
		if r.Host != host || len(origins) > 1 || (len(origins) == 1 && origins[0] != "http://"+host) {
			http.Error(w, "Forbidden", 403)
			return
		}
		if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), secret) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="OpenDive"`)
			http.Error(w, "Unauthorized", 401)
			return
		}
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			http.Error(w, "Use POST", 405)
			return
		}
		kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || kind != "application/json" {
			http.Error(w, "Expected JSON", 415)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "Server busy", 429)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mcpLimit))
		if err != nil {
			http.Error(w, "Could not read request", 413)
			return
		}
		m, reply := decodeMCP(data)
		if reply == nil && m.id != nil {
			reply = m.checkHeaders(r.Header)
		}
		if reply == nil {
			reply = m.process(r.Context(), call)
		}
		if r.Context().Err() != nil {
			return
		}
		if reply == nil {
			w.WriteHeader(202)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.Error != nil {
			status := 400
			if reply.Error.Code == -32601 && m.version == mcpCurrent {
				status = 404
			}
			w.WriteHeader(status)
		}
		_ = json.NewEncoder(w).Encode(reply)
	})
}
