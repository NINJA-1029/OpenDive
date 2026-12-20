package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Keep the desktop voice warm across responses. Only base64-encoded text
// crosses stdin. Acknowledgement is sent after playback actually finishes.
// Closing the parent pipe also ends the worker if the host disappears.
const playbackScript = speechSetup + `
$reader=[IO.StreamReader]::new([Console]::OpenStandardInput(),[Text.Encoding]::ASCII)
$writer=[Console]::OpenStandardOutput()
$voice=[System.Speech.Synthesis.SpeechSynthesizer]::new()
try {
    if ($env:OD_VOICE) { $voice.SelectVoice($env:OD_VOICE) }
    while ($null -ne ($line=$reader.ReadLine())) {
        $text=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($line))
        $voice.Speak([string]$text)
        $writer.WriteByte(1)
        $writer.Flush()
    }
} catch { exit 14 }
finally { $voice.Dispose() }
`

type voicePlayer struct {
	mu     sync.Mutex
	parent context.Context
	script string
	cmd    *exec.Cmd
	input  io.WriteCloser
	output io.ReadCloser
}

func newPlayback(parent context.Context) (func(context.Context, string) error, <-chan struct{}) {
	done := make(chan struct{})
	p := &voicePlayer{parent: parent, script: playbackScript}
	context.AfterFunc(parent, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.close()
		close(done)
	})
	go func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		_ = p.start()
	}()
	return p.play, done
}
func (p *voicePlayer) start() error {
	if p.cmd != nil {
		return nil
	}
	if err := p.parent.Err(); err != nil {
		return err
	}
	dir, err := speechSystemDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(p.parent, path, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", p.script)
	cmd.Env = speechEnv(choices())
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	p.input, p.output, p.cmd = in, out, cmd
	return nil
}
func (p *voicePlayer) close() {
	if p.cmd == nil {
		return
	}
	_ = p.input.Close()
	_ = p.cmd.Process.Kill()
	_ = p.cmd.Wait()
	p.cmd = nil
}
func (p *voicePlayer) play(ctx context.Context, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.start(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	// Interrupt even a blocking Speak call. A cancelled worker is never reused.
	proc := p.cmd.Process
	stop := context.AfterFunc(ctx, func() { _ = proc.Kill() })

	line := base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(text))) + "\n"
	_, err := io.WriteString(p.input, line)
	var ack [1]byte
	if err == nil {
		_, err = io.ReadFull(p.output, ack[:])
	}
	if !stop() || err != nil || ack[0] != 1 || ctx.Err() != nil {
		p.close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("speech playback unavailable")
	}
	return nil
}
