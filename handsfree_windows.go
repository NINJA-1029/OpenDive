package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
    $default=$installed | Where-Object { $_.Culture.Name -eq [cultureinfo]::CurrentUICulture.Name } | Select-Object -First 1
    if (!$default) { $default=$installed | Where-Object { $_.Culture.TwoLetterISOLanguageName -eq 'en' } | Select-Object -First 1 }
    if (!$default) { $default=$installed | Select-Object -First 1 }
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
    $engine.SetInputToDefaultAudioDevice()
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
	return readPhrases(ctx, continuousScript, onPhrase)
}

func readPhrases(ctx context.Context, script string, onPhrase func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := speechSystemDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, path, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "OPENDIVE_PARENT="+strconv.Itoa(os.Getpid()))
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("could not start the speech pipe")
	}
	if err := cmd.Start(); err != nil {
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
			return errors.New("check the microphone, its permissions and the Windows default input device")
		}
	}
	return errors.New("hands-free recognition ended unexpectedly")
}
