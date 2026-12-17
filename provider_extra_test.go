package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestResponsesPlanner(t *testing.T) {
	p := Provider{Vendor: "responses", Model: "gpt-5.4-mini", Key: "test-secret"}
	req, err := visionRequest(context.Background(), p, "What is visible?", []byte("ABC"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.String() != "https://api.openai.com/v1/responses" || req.Header.Get("Authorization") != "Bearer "+p.Key {
		t.Fatal("incorrect endpoint or authorization")
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Instructions string
		Store        *bool
		ToolChoice   string `json:"tool_choice"`
		Input        []struct {
			Role    string
			Content []struct {
				Type, Text string
				Image      string `json:"image_url"`
			}
		}
		Text struct{ Format struct{ Type string } }
	}
	if json.Unmarshal(raw, &body) != nil || body.Instructions == "" || body.Store == nil || *body.Store || body.ToolChoice != "none" || body.Text.Format.Type != "json_object" || strings.Contains(string(raw), p.Key) {
		t.Fatal("unexpected Responses envelope")
	}
	if len(body.Input) != 1 || body.Input[0].Role != "user" || len(body.Input[0].Content) != 2 {
		t.Fatal("unexpected input")
	}
	content := body.Input[0].Content
	if content[0].Type != "input_image" || content[0].Image != "data:image/jpeg;base64,QUJD" || content[1].Type != "input_text" || !strings.Contains(content[1].Text, "What is visible?") {
		t.Fatal("incorrect image or text")
	}
	const message = `{"type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"{\"kind\":\"done\",\"text\":\"Calculator\"}"}]}`
	const response = `{"status":"completed","output":[{"type":"reasoning"},` + message + `]}`
	a, err := readVisionReply("responses", []byte(response))
	if err != nil || a.Kind != "done" || a.Text != "Calculator" {
		t.Fatal(a, err)
	}
	for _, bad := range []string{
		strings.Replace(response, "completed", "incomplete", 1), strings.Replace(response, "output_text", "refusal", 1), strings.Replace(response, "reasoning", "function_call", 1),
		strings.Replace(response, "assistant", "user", 1), strings.Replace(response, message, message+","+message, 1), `{"status":"completed","output":[]}`,
	} {
		if _, err := readVisionReply("responses", []byte(bad)); err == nil {
			t.Errorf("accepted invalid Responses reply %s", bad)
		}
	}
	for _, extra := range []string{`"tool_calls":[{}]`, `"function_call":{}`, `"refusal":"denied"`} {
		bad := `{"choices":[{"finish_reason":"stop","message":{"content":"{\"kind\":\"wait\"}",` + extra + `}}]}`
		if _, err := readVisionReply("openai", []byte(bad)); err == nil {
			t.Fatal("accepted ambiguous tool response")
		}
	}
}

const codexStart = `{"type":"thread.started","thread_id":"test"}
{"type":"turn.started"}
`
const codexMessage = `{"type":"item.completed","item":{"type":"agent_message","text":"{\"kind\":\"done\",\"text\":\"Ready\"}"}}
`
const codexEnd = `{"type":"turn.completed"}
`

func TestCodexTurnIntegrity(t *testing.T) {
	if checkProvider(Provider{Vendor: "codex"}) != nil {
		t.Fatal("CLI default model rejected")
	}
	for _, p := range []Provider{{Vendor: "codex", Endpoint: "https://example.org"}, {Vendor: "codex", Model: "--fake"}, {Vendor: "codex", Key: "secret"}} {
		if checkProvider(p) == nil {
			t.Fatal("invalid options accepted")
		}
	}
	for _, s := range []string{codexStart + codexMessage, codexStart + codexEnd, codexStart + codexMessage + codexMessage + codexEnd, codexMessage + codexEnd,
		codexStart + codexMessage + codexEnd + codexEnd, codexStart + `{"type":"error","message":"private-sample"}` + "\n" + codexMessage + codexEnd,
		codexStart + `{"type":"item.started","item":{"type":"command_execution"}}` + "\n" + codexMessage + codexEnd,
		codexStart + `{"type":"item.completed","item":{"type":"mcp_tool_call"}}` + "\n" + codexMessage + codexEnd,
	} {
		if _, err := readCodexEvents(strings.NewReader(s)); err == nil || strings.Contains(err.Error(), "private-sample") {
			t.Fatalf("invalid stream accepted or exposed, error %v", err)
		}
	}
	a, err := readCodexEvents(strings.NewReader(codexStart + codexMessage + codexEnd))
	if err != nil || a.Text != "Ready" {
		t.Fatal(a, err)
	}
}

// Run this test executable as a deterministic stand-in for the external CLI.
// It can inspect its own environment, arguments, working directory and stdin.
func TestCodexFixture(t *testing.T) {
	args := strings.Join(os.Args, " ")
	if !strings.Contains(args, "-- exec --ignore-user-config") {
		return
	}
	b, err := os.ReadFile("window.jpg")
	if err != nil || string(b) != "fixture" || os.Getenv("OPENDIVE_MCP_TOKEN") != "" || os.Getenv("OPENAI_API_KEY") != "" || strings.Contains(args, "private-task") {
		os.Exit(3)
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil || !strings.Contains(string(input), "private-task") {
		os.Exit(4)
	}
	if strings.Contains(string(input), "wait-for-stop") {
		time.Sleep(10 * time.Second)
	}
	fmt.Print(codexStart + codexMessage + codexEnd)
	os.Exit(0)
}
func TestCodexSubprocess(t *testing.T) {
	tmp := t.TempDir()
	for _, k := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(k, tmp)
	}
	t.Setenv("OPENDIVE_MCP_TOKEN", "private-token")
	t.Setenv("OPENAI_API_KEY", "private-token")
	args := codexArgs("")
	joined := strings.Join(args, " ")
	for _, required := range []string{"--ignore-user-config", "--sandbox read-only", "--ephemeral", "--json", "--image window.jpg", "features.shell_tool=false", "features.apps=false", "web_search=\"disabled\""} {
		if !strings.Contains(joined, required) {
			t.Fatal("missing option", required)
		}
	}
	file, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(ctx context.Context, task string) (Action, error) {
		cmd := exec.CommandContext(ctx, file, append([]string{"-test.run=^TestCodexFixture$", "--"}, args...)...)
		return runCodexPlanner(ctx, cmd, []byte(task), []byte("fixture"))
	}
	a, err := run(context.Background(), "private-task")
	if err != nil || a.Text != "Ready" {
		t.Fatalf("unexpected reply %v %v", a, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err = run(ctx, "private-task wait-for-stop"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("timeout not propagated", err)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "OpenDive-vision-") {
			t.Error("left a screenshot on disk")
		}
	}
}

func TestVisionAnnotations(t *testing.T) {
	for _, valid := range []string{
		`{"kind":"point","x":0,"y":1000,"text":"தேடு"}`,
		`{"kind":"circle","x":100,"y":500,"amount":500}`,
		`{"kind":"highlight","x":100,"y":500,"x2":450,"y2":590}`,
		`{"kind":"arrow","x":400,"y":0,"x2":400,"y2":100}`,
	} {
		if _, err := readVisionAction(valid); err != nil {
			t.Errorf("valid annotation rejected %s", valid)
		}
	}
	for _, invalid := range []string{
		`{"kind":"point","x":0,"y":1000}`,
		`{"kind":"point","x":0,"y":0,"text":"` + strings.Repeat("a", 151) + `"}`,
		`{"kind":"point","x":0,"y":0,"text":"first\nsecond"}`,
		`{"kind":"point","x":0,"y":0,"text":"A\u202eB"}`,
		`{"kind":"circle","x":100,"y":500,"amount":501}`,
		`{"kind":"circle","x":100,"y":500,"amount":0}`,
		`{"kind":"highlight","x":100,"y":500,"x2":450}`,
		`{"kind":"arrow","x":400,"y":0,"x2":1001,"y2":100}`,
		`{"kind":"arrow","x":400,"y":0,"x2":400,"y2":100,"key":"enter"}`,
	} {
		if _, err := readVisionAction(invalid); err == nil {
			t.Errorf("invalid annotation accepted %s", invalid)
		}
	}
}
