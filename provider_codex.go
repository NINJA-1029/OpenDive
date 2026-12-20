package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

var errCodexUnavailable = errors.New("Install the current native Codex CLI on PATH and sign in with codex login")
var errCodexFailure = errors.New("Codex could not complete the request. Check the CLI version, login and model access")

// Only a native executable is accepted. Never interpret a cmd/ps1 shim or
// an application-supplied command line, working directory or executable path.
func nativeCodex() (string, error) {
	name := "codex"
	if runtime.GOOS == "windows" {
		name = "codex.exe"
	}
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) && strings.EqualFold(filepath.Base(path), name) {
		return path, nil
	}
	if runtime.GOOS == "windows" {
		// npm can put only the launcher on PATH. Locate the native Windows package
		// relative to a global npm install, without running the launcher.
		shim, err := exec.LookPath("codex.cmd")
		if err == nil && filepath.IsAbs(shim) {
			base := filepath.Join(filepath.Dir(shim), "node_modules", "@openai", "codex")
			for _, pkg := range []string{filepath.Join(base, "node_modules", "@openai", "codex-win32-x64"), base} {
				for _, dir := range []string{"bin", "codex"} {
					path := filepath.Join(pkg, "vendor", "x86_64-pc-windows-msvc", dir, name)
					if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
						return path, nil
					}
				}
			}
		}
	}
	return "", errCodexUnavailable
}

func codexEnv() []string {
	var env []string
	// Keep the user's sign-in location, but do not pass model API keys,
	// MCP tokens, proxy variables or alternate provider endpoints to the child.
	for _, name := range []string{"SystemRoot", "SystemDrive", "PATH", "PATHEXT", "COMSPEC", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "ProgramFiles", "ProgramFiles(x86)", "TEMP", "TMP", "HOME", "LANG", "CODEX_HOME", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func codexArgs(model string) []string {
	args := []string{"exec", "--ignore-user-config", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--json", "--color", "never",
		"-c", `web_search="disabled"`, "-c", `approval_policy="never"`, "-c", "mcp_servers={}", "-c", "project_doc_max_bytes=0",
		"-c", "skills.include_instructions=false", "-c", "analytics.enabled=false"}
	for _, feature := range []string{"shell_tool", "unified_exec", "shell_snapshot", "apps", "plugins", "hooks", "browser_use", "computer_use", "image_generation", "multi_agent", "multi_agent_v2", "view_image", "code_mode", "memories"} {
		args = append(args, "-c", "features."+feature+"=false")
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return append(args, "--image", "window.jpg", "--", "-")
}

// Fail closed on tool events, extra messages, partial turns and unexpected
// formats. No command output or CLI error details are forwarded to the page.
func readCodexEvents(reader io.Reader) (Action, error) {
	r := &io.LimitedReader{R: reader, N: 1 << 20}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	started, complete := false, false
	var raw string
	for scanner.Scan() {
		var event struct {
			Type string
			Item struct{ Type, Text string }
		}
		if complete || !utf8.Valid(scanner.Bytes()) || json.Unmarshal(scanner.Bytes(), &event) != nil {
			return Action{}, errVisionReply
		}
		switch event.Type {
		case "thread.started":
			if started {
				return Action{}, errVisionReply
			}
		case "turn.started":
			if started {
				return Action{}, errVisionReply
			}
			started = true
		case "item.started", "item.updated", "item.completed":
			if !started {
				return Action{}, errVisionReply
			}
			switch event.Item.Type {
			case "reasoning":
			case "agent_message":
				if event.Type == "item.completed" {
					if raw != "" || event.Item.Text == "" {
						return Action{}, errVisionReply
					}
					raw = event.Item.Text
				}
			default:
				return Action{}, errors.New("Codex requested an unsupported tool. The plan was rejected")
			}
		case "turn.completed":
			if !started || raw == "" {
				return Action{}, errVisionReply
			}
			complete = true
		default:
			return Action{}, errCodexFailure
		}
	}
	if scanner.Err() != nil || !complete || r.N == 0 {
		return Action{}, errCodexFailure
	}
	return readVisionAction(raw)
}

func codexPlanner(parent context.Context, model string, task, jpeg []byte) (Action, error) {
	binary, err := nativeCodex()
	if err != nil {
		return Action{}, err
	}
	if err := usage.reserve(parent, "codex", len(jpeg) > 0); err != nil {
		return Action{}, err
	}
	ctx, cancel := context.WithTimeout(parent, 88*time.Second)
	defer cancel()
	args := codexArgs(model)
	if len(jpeg) == 0 {
		args = append(args[:len(args)-4], "--", "-")
	}
	return runCodexPlanner(ctx, exec.CommandContext(ctx, binary, args...), task, jpeg)
}

func runCodexPlanner(ctx context.Context, cmd *exec.Cmd, task, jpeg []byte) (Action, error) {
	if err := ctx.Err(); err != nil {
		return Action{}, err
	}
	dir, err := os.MkdirTemp("", "OpenDive-vision-")
	if err != nil {
		return Action{}, errors.New("Cannot create a temporary directory for Codex")
	}
	defer os.RemoveAll(dir)
	rules := conversationRules
	if len(jpeg) > 0 {
		rules = visionRules
		if err = os.WriteFile(filepath.Join(dir, "window.jpg"), jpeg, 0600); err != nil {
			return Action{}, errors.New("Could not prepare the temporary Codex image")
		}
	}
	cmd.Dir = dir
	cmd.Env = codexEnv()
	cmd.WaitDelay = time.Second
	hideVisionConsole(cmd)
	cmd.Stdin = strings.NewReader(rules + "\nUse only the supplied context and this task JSON. Return a single plain JSON object without tool calls.\n" + string(task))
	output, err := cmd.StdoutPipe()
	if err != nil {
		return Action{}, errCodexFailure
	}
	if err = cmd.Start(); err != nil {
		return Action{}, errCodexUnavailable
	}
	stop := context.AfterFunc(ctx, func() { _ = output.Close() })
	a, parseErr := readCodexEvents(output)
	stop()
	if parseErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return Action{}, ctx.Err()
	}
	if parseErr != nil {
		return Action{}, parseErr
	}
	if waitErr != nil {
		return Action{}, errCodexFailure
	}
	return a, nil
}
