package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"

	"os/exec"
	"path/filepath"

	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

const desktopRecognizer = speechSetup + `
$stage=11
$engine=$null
try {
    $installed=[System.Speech.Recognition.SpeechRecognitionEngine]::InstalledRecognizers()
    $default=$installed | Where-Object { $_.Culture.Name -eq [cultureinfo]::CurrentUICulture.Name -and $_.Culture.TwoLetterISOLanguageName -eq 'en' } | Select-Object -First 1
    if (!$default) { $default=$installed | Where-Object { $_.Culture.TwoLetterISOLanguageName -eq 'en' } | Select-Object -First 1 }
    if (!$default) { $default=$installed | Select-Object -First 1 }
    if ($env:OD_LANGUAGE) { $default=$installed | Where-Object { $_.Culture.Name -eq $env:OD_LANGUAGE } | Select-Object -First 1 }
    if (!$default) { exit 11 }
    $engine=[System.Speech.Recognition.SpeechRecognitionEngine]::new($default)
    $engine.LoadGrammar([System.Speech.Recognition.DictationGrammar]::new())
    $engine.EndSilenceTimeout=[TimeSpan]::FromMilliseconds(400)
    $engine.EndSilenceTimeoutAmbiguous=[TimeSpan]::FromMilliseconds(720)
    $stage=12
`

const endRecognizer = `
} catch { exit $stage }
finally { if ($engine) { $engine.Dispose() } }
`

// Keep the microphone open in one process. Reuse the recognizer through
// silent intervals. If the desktop exits unexpectedly, close the microphone.
const continuousScript = desktopRecognizer + `
    $parentProcess=[Diagnostics.Process]::GetProcessById([int]$env:OPENDIVE_PARENT)
    $writer=[Console]::OpenStandardOutput()
` + connectInput + `
    while (!$parentProcess.HasExited) {
        $r=$engine.Recognize([TimeSpan]::FromSeconds(2))
        if ($r -and $r.Text) {
            $line=[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($r.Text)) + [char]10
            $data=[Text.Encoding]::ASCII.GetBytes($line)
            $writer.Write($data,0,$data.Length)
            $writer.Flush()
        }
    }
` + endRecognizer

const heldScript = desktopRecognizer + `
    $inputStream=[Console]::OpenStandardInput()
    $audio=[IO.MemoryStream]::new()
    $inputStream.CopyTo($audio)
    $audio.Position=0
    $engine.SetInputToWaveStream($audio)
    $stage=13
    $segments=[Collections.Generic.List[string]]::new()
    while ($true) {
        try { $result=$engine.Recognize() }
        catch { if ($segments.Count) { break } else { throw } }
        if (!$result) { break }
        if ($result.Text) { $segments.Add($result.Text) }
    }
    if (!$segments.Count) { exit 13 }
    $data=[Text.Encoding]::UTF8.GetBytes(($segments -join ' '))
    [Console]::OpenStandardOutput().Write($data,0,$data.Length)
` + endRecognizer

func speechSystemDir() (string, error) {
	var path [32768]uint16
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		return "", errors.New("cannot locate Windows speech components")
	}
	return syscall.UTF16ToString(path[:n]), nil
}

func continuousSpeech(ctx context.Context, onPhrase func(string)) error {
	if bundledWhisper == "yes" {
		return consoleWhisper(ctx, func(kind, text string) {
			if kind == "final" && ctx.Err() == nil {
				onPhrase(text)
			}
		})
	}
	return readPhrases(ctx, continuousScript, onPhrase)
}

func desktopWorker(ctx context.Context, script string) (*exec.Cmd, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := speechSystemDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, path, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)

	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.WaitDelay = time.Second
	return cmd, nil
}

func readPhrases(ctx context.Context, script string, onPhrase func(string)) error {
	cmd, err := desktopWorker(ctx, script)
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("could not start the speech pipe")
	}
	finish, err := startRecognizer(ctx, cmd, choices())
	if err != nil {
		return errors.New("could not start Windows PowerShell for local speech recognition")
	}
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 1024), 16384)
	for lines.Scan() {
		if ctx.Err() != nil {
			break
		}
		raw, err := base64.StdEncoding.DecodeString(lines.Text())
		if err != nil || len(raw) > 6000 || !utf8.Valid(raw) {
			continue
		}
		if phrase := strings.TrimSpace(string(raw)); phrase != "" {
			onPhrase(phrase)
		}
	}
	if lines.Err() != nil {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if problem := finish(); problem != nil && ctx.Err() == nil {
		return problem
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && lines.Err() == nil {
		return nil
	}
	var failure *exec.ExitError
	if errors.As(err, &failure) {
		switch failure.ExitCode() {
		case 10:
			return errors.New("Windows desktop speech components are unavailable")
		case 11:
			return errors.New("install a Windows desktop speech language pack to use hands-free mode")
		case 12:
			return errors.New("Check Windows mic access and default input.")
		}
	}
	return errors.New("hands-free recognition ended unexpectedly")
}

// Recognition callbacks run on CLR worker threads. A small typed event sink
// writes immediately, without waiting for a PowerShell event pump or polling.
const speechEvents = `
    Add-Type -ReferencedAssemblies @("System.dll",[System.Speech.Recognition.SpeechRecognitionEngine].Assembly.Location) -TypeDefinition @'
using System;
using System.IO;
using System.Text;
using System.Speech.Recognition;
public static class OpenDiveEvents {
    static readonly Stream output = Console.OpenStandardOutput();
    public static void Emit(string kind, string text) {
        byte[] bytes = Encoding.ASCII.GetBytes(Convert.ToBase64String(Encoding.UTF8.GetBytes(kind+"|"+text))+"\n");
        lock(output) { output.Write(bytes,0,bytes.Length); output.Flush(); }
    }
    public static volatile bool HasSignal;
    public static void Attach(SpeechRecognitionEngine engine) {
        engine.AudioLevelUpdated += (s,e) => { if(e.AudioLevel > 1) HasSignal=true; Emit("level",e.AudioLevel.ToString(System.Globalization.CultureInfo.InvariantCulture)); };
        engine.SpeechDetected += (s,e) => Emit("start","");
        engine.SpeechHypothesized += (s,e) => Emit("partial",e.Result.Text);
        engine.SpeechRecognized += (s,e) => {
            if(e.Result.Confidence >= 0.55) Emit("final",e.Result.Text);
            else Emit("uncertain","");
        };
        engine.SpeechRecognitionRejected += (s,e) => Emit("rejected","");
        engine.RecognizeCompleted += (s,e) => Emit("error","Speech recognition stopped.");
    }
}
'@
`

// Give short commands explicit acoustic alternatives alongside free dictation.
// A missing grammar must not prevent a working dictation engine from starting.
const commandGrammar = `
    if ($default.Culture.TwoLetterISOLanguageName -eq 'en') {
        try {
            $words = [System.Speech.Recognition.Choices]::new()
            $words.Add([string[]]@('open calculator','open notepad','open paint','open clock',
                'what time is it','what day is it','help','stop listening','stop','cancel',
                'scroll up','scroll down','next tab','previous tab','new tab','zoom in','zoom out',
                'volume up','volume down','pause music','resume music','next track','previous track'))
            $builder = [System.Speech.Recognition.GrammarBuilder]::new()
            $builder.Culture = $default.Culture
            $cue = [System.Speech.Recognition.Choices]::new([string[]]@('Lilly','Lily','Open Dive'))
            $prefix = [System.Speech.Recognition.GrammarBuilder]::new()
            $prefix.Culture = $default.Culture
            $prefix.Append($cue)
            $builder.Append($prefix,0,1)
            $builder.Append($words)
            $engine.LoadGrammar([System.Speech.Recognition.Grammar]::new($builder))
        } catch { }
    }
`

const conversationScript = desktopRecognizer + commandGrammar + speechEvents + `
    $parentProcess=[Diagnostics.Process]::GetProcessById([int]$env:OPENDIVE_PARENT)
` + connectInput + `
    [OpenDiveEvents]::Attach($engine)
    $engine.RecognizeAsync([System.Speech.Recognition.RecognizeMode]::Multiple)
    [OpenDiveEvents]::Emit("ready","")
    $elapsed=0
    while (!$parentProcess.WaitForExit(1000)) {
        $elapsed++
        if($elapsed -eq 8 -and ![OpenDiveEvents]::HasSignal) {
            [OpenDiveEvents]::Emit("silent","")
        }
    }
` + endRecognizer

func conversationSpeech(ctx context.Context, event func(string, string)) error {
	script := conversationScript
	if ctx.Value(longPauseKey{}) == true {
		script = strings.NewReplacer("Milliseconds(400)", "Milliseconds(1000)", "Milliseconds(720)", "Milliseconds(1450)").Replace(script)
	}
	return readPhrases(ctx, script, func(line string) {
		kind, text, ok := strings.Cut(line, "|")
		if ok {
			event(kind, text)
		}
	})
}

func (i *islandHost) voiceFocus() voiceFocus {
	f := foregroundFocus()
	if f.window == i.host.Load() {
		return voiceFocus{}
	}
	return f
}

func foregroundFocus() voiceFocus {
	h, _, _ := getFront.Call()
	if h == 0 {
		return voiceFocus{}
	}
	t := winTarget{handle: h}
	t.thread, t.pid = ownerOf(h)
	if t.thread == 0 || t.pid == 0 {
		return voiceFocus{}
	}
	proc, err := syscall.OpenProcess(0x1000, false, t.pid)
	if err != nil {
		return voiceFocus{}
	}
	t.processBorn = processBirth(proc)
	syscall.CloseHandle(proc)
	if t.processBorn == 0 {
		return voiceFocus{}
	}
	// Unlike reviewed background input, voice needs an actual focused
	// control. A remembered caret can belong to a previous editor.
	var info guiThreadInfo
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := getFocusInfo.Call(t.thread, uintptr(unsafe.Pointer(&info)))
	const menuOrMove = 0x1e // GUI_INMOVESIZE and all GUI_*MENUMODE flags
	if ok == 0 || info.active != h || info.flags&menuOrMove != 0 || !t.owns(info.focus) || !t.front() {
		return voiceFocus{}
	}
	return voiceFocus{window: h, thread: t.thread, control: info.focus, pid: t.pid, processBorn: t.processBorn}
}

// Operate on the foreground only. Never activate a different app or read a
// screenshot, document, selection or clipboard to fulfill a voice command.
func voiceAction(ctx context.Context, a Action, expected voiceFocus) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.Kind == "media" {
		if a.Key == "pause" || a.Key == "play" {
			return runMedia(ctx, a.Key, mediaScript)
		}
		key := map[string]uint32{"quieter": 0xae, "louder": 0xaf, "toggle": 0xb3, "next": 0xb0, "back": 0xb1}[a.Key]
		if key == 0 || escapeDown() {
			return interrupted
		}
		return sendRecords(keyboardRecord(key, 1), keyboardRecord(key, 3))
	}
	if a.Kind == "open" {
		return perform(ctx, "", "drive", a)
	}
	if !expected.matches(foregroundFocus()) {
		return inactive
	}
	t, err := inspectWindowFrame(expected.window)
	if err != nil || t.pid != expected.pid || t.thread != expected.thread || t.processBorn != expected.processBorn {
		return inactive
	}
	app := strings.ToLower(t.App)
	browser := app == "msedge.exe" || app == "chrome.exe" || app == "firefox.exe" || app == "brave.exe"
	if !browser && app != "notepad.exe" {
		return inactive
	}
	if a.Kind == "type" {
		if app != "notepad.exe" {
			return inactive
		}
		return t.typeVoice(ctx, a.Text, expected)
	}
	if a.Kind == "press" && ((!browser && strings.HasPrefix(a.Key, "ctrl+")) || (browser && (a.Key == "home" || a.Key == "end"))) {
		return inactive
	}
	if err := t.check(ctx, true, false); err != nil {
		return err
	}
	if !expected.matches(foregroundFocus()) {
		return inactive
	}
	if a.Kind == "press" {
		if a.Key == "pageup" || a.Key == "pagedown" || a.Key == "home" || a.Key == "end" {
			return t.postKey(expected.control, uintptr(vkByName[a.Key]))
		}
		// Browser shortcuts require real modifier state. Send the whole
		// chord in a single batch immediately after the focus check.
		return drivePress(a.Key)
	}
	if a.Kind == "scroll" {
		// Let the focused control handle WM_MOUSEWHEEL or pass it to its
		// parent. Never select a different child under the pointer.
		return t.post(expected.control, 0x20a, uintptr(uint16(-a.Amount*120))<<16, t.point(500, 500).words())
	}
	return unknownAction
}
