package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Enabled only for builds packaged with the matching CPU runtime and model.
var bundledWhisper = "no"

const whisperModel = "ggml-base.en-q5_1.bin"

// WinMM delivers 50 ms, mono, 16 kHz PCM blocks. Keep a short pre-roll so
// waiting for two voiced blocks doesn't clip the beginning of a command.
type speechGate struct {
	pre, utterance []byte
	noise          float64
	voiced, quiet  int
	discard        bool
	longPause      bool
}

func rms16(buf []byte) float64 {
	var square float64
	for i := 1; i < len(buf); i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(buf[i-1 : i+1])))
		square += x * x
	}
	return math.Sqrt(square / float64(max(1, len(buf)/2)))
}

func (g *speechGate) endBlocks() int {
	if g.longPause {
		return 20
	}
	return 13
}

func (g *speechGate) push(block []byte, level float64) (string, []byte) {
	loud := level > max(150., g.noise*2.8)
	if g.discard {
		if loud {
			g.quiet = 0
		} else {
			g.quiet++
		}
		if g.quiet >= 12 {
			*g = speechGate{noise: g.noise, longPause: g.longPause}
		}
		return "", nil
	}
	if g.utterance == nil {
		if len(g.pre) >= 8000 {
			g.pre = g.pre[len(g.pre)-6400:]
		}
		g.pre = append(g.pre, block...)
		if !loud {
			g.voiced = 0
			g.noise = .96*g.noise + .04*level
			return "", nil
		}
		g.voiced++
		if g.voiced < 2 {
			return "", nil
		}
		g.utterance, g.pre = g.pre, nil
		return "start", nil
	}
	g.utterance = append(g.utterance, block...)
	if loud {
		g.quiet = 0
		g.voiced++
	} else {
		g.quiet++
	}
	if len(g.utterance) >= 32000*12 {
		// Never run a truncated command or treat its tail as a new command.
		*g = speechGate{discard: true, noise: g.noise, longPause: g.longPause}
		return "uncertain", nil
	}
	if g.quiet < g.endBlocks() {
		return "", nil
	}
	audio, count := g.utterance, g.voiced
	*g = speechGate{noise: g.noise, longPause: g.longPause}
	if count < 4 {
		return "empty", nil
	}
	return "decode", audio
}

type whisperResult struct {
	kind, text string
	err        error
}

func parseWhisper(data []byte) whisperResult {
	var out struct {
		Transcription []struct {
			Text   string
			Tokens []struct {
				ID int
				P  float64
			}
		}
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &out) != nil || out.Transcription == nil {
		return whisperResult{err: errors.New("Whisper returned unreadable audio results. Re-extract the ZIP.")}
	}
	var phrase []string
	for _, part := range out.Transcription {
		var confidence float64
		n := 0
		for _, token := range part.Tokens {
			if token.ID >= 50256 {
				continue
			}
			confidence += token.P
			n++
		}
		if n == 0 || confidence/float64(n) < 0.55 {
			return whisperResult{kind: "uncertain"}
		}
		phrase = append(phrase, strings.TrimSpace(part.Text))
	}
	text := strings.TrimSpace(strings.Join(phrase, " "))
	if text == "" {
		return whisperResult{kind: "empty"}
	}
	if len(text) > 1200 || strings.HasPrefix(text, "[") || strings.HasPrefix(text, "(") {
		return whisperResult{kind: "uncertain"}
	}
	return whisperResult{kind: "final", text: text}
}

var prepareWhisper = func(*exec.Cmd) {}

func decodeWhisper(parent context.Context, dir, exe string, pcm []byte) whisperResult {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	threads := strconv.Itoa(min(4, max(1, runtime.NumCPU()-1)))
	cmd := exec.CommandContext(ctx, exe, "-m", whisperModel, "-l", "en", "-t", threads, "-ng", "-np", "-nt", "-bs", "1", "-bo", "1", "-sns", "-ojf", "-of", "-", "-f", "-")
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(monoWave(pcm))
	prepareWhisper(cmd)
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return whisperResult{err: errors.New("Whisper timed out. Try a shorter phrase.")}
	}
	if err != nil {
		return whisperResult{err: errors.New("Whisper failed. Check the extracted whisper folder and Visual C++ x64 runtime.")}
	}
	return parseWhisper(data)
}

func whisperFiles() (string, string, error) {
	app, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(filepath.Dir(app), "whisper")
	exe := filepath.Join(dir, "whisper-cli.exe")
	for _, p := range []string{exe, filepath.Join(dir, whisperModel), filepath.Join(dir, "whisper.dll")} {
		if f, e := os.Stat(p); e != nil || !f.Mode().IsRegular() {
			return "", "", errors.New("Whisper files missing. Extract the entire ZIP before starting.")
		}
	}
	return dir, exe, nil
}

type audioSource func(context.Context, func([]byte) error) error

func liveWhisper(parent context.Context, capture audioSource, decode func(context.Context, []byte) whisperResult, event func(string, string)) error {
	ctx, cancel := context.WithCancel(parent)
	var pending chan whisperResult
	defer func() {
		cancel()
		if pending != nil {
			<-pending
		}
	}()
	gate := speechGate{longPause: parent.Value(longPauseKey{}) == true}
	blocks := 0
	signal := false
	return capture(ctx, func(block []byte) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if blocks == 0 {
			event("ready", "")
		}
		blocks++
		rms := rms16(block)
		event("level", strconv.Itoa(min(100, int(rms/45))))
		signal = signal || rms > 150
		if blocks == 160 && !signal {
			event("silent", "")
		}
		// Keep draining the device while decoding. Never queue stale commands.
		if pending != nil {
			// If speech overlaps decoding, discard the entire overlapping phrase.
			if rms > max(150., gate.noise*2.8) {
				gate.discard = true
			}
			if gate.discard {
				gate.push(block, rms)
			}
			select {
			case r := <-pending:
				pending = nil
				if r.err != nil {
					return r.err
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				event(r.kind, r.text)
			default:
			}
			return nil
		}
		kind, pcm := gate.push(block, rms)
		if kind == "decode" {
			event("decoding", "")
			pending = make(chan whisperResult, 1)
			go func(ch chan<- whisperResult) { ch <- decode(ctx, pcm) }(pending)
		} else if kind != "" {
			event(kind, "")
		}
		return nil
	})
}
