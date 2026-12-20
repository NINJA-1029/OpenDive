package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Windows PowerShell supplies the desktop .NET speech assembly. Only fixed
// scripts go on the command line. User and model text travel over a UTF-8 pipe.
const speechSetup = `
$ErrorActionPreference = 'Stop'
try { Add-Type -AssemblyName System.Speech } catch { exit 10 }
`

const dictateScript = speechSetup + `
$fail = 11
$engine = $null
try {
    $packs = [System.Speech.Recognition.SpeechRecognitionEngine]::InstalledRecognizers()
    if (!$packs.Count) { exit 11 }
    $pack = $packs | Where-Object { $_.Culture.Name -eq [cultureinfo]::CurrentUICulture.Name } | Select-Object -First 1
    if (!$pack) { $pack = $packs | Where-Object { $_.Culture.TwoLetterISOLanguageName -eq 'en' } | Select-Object -First 1 }
    if (!$pack) { $pack = $packs[0] }
    if ($env:OD_LANGUAGE) { $pack=$packs | Where-Object { $_.Culture.Name -eq $env:OD_LANGUAGE } | Select-Object -First 1
        if (!$pack) { exit 11 }
    }
    $engine = [System.Speech.Recognition.SpeechRecognitionEngine]::new($pack)
    $engine.LoadGrammar([System.Speech.Recognition.DictationGrammar]::new())
    $fail = 12
    ` + connectInput + `
    $result = $engine.Recognize([TimeSpan]::FromSeconds(8))
    if (!$result -or !$result.Text) { exit 13 }
    $bytes = [Text.Encoding]::UTF8.GetBytes($result.Text)
    [Console]::OpenStandardOutput().Write($bytes, 0, $bytes.Length)
} catch { exit $fail }
finally { if ($engine) { $engine.Dispose() } }
`

const readSpeechText = `
$reader = [IO.StreamReader]::new([Console]::OpenStandardInput(), [Text.Encoding]::UTF8)
$plain = $reader.ReadToEnd()
`

const replyScript = speechSetup + readSpeechText + `
$voice = $null
try {
    $voice = [System.Speech.Synthesis.SpeechSynthesizer]::new()
    if ($env:OD_VOICE) { $voice.SelectVoice($env:OD_VOICE) }
    $voice.Speak([string]$plain)
} catch { exit 14 }
finally { if ($voice) { $voice.Dispose() } }
`

func voiceProcess(ctx context.Context, script, input string) (string, error) {
	return voiceProcessWith(ctx, script, input, choices())
}
func voiceProcessWith(ctx context.Context, script, input string, p speechOptions) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Select the OS copy even if the current directory contains an executable
	// with the same name.
	var dir [32768]uint16
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return "", errors.New("cannot locate Windows PowerShell")
	}
	path := filepath.Join(syscall.UTF16ToString(dir[:n]), "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, path, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	cmd.Env = speechEnv(p)
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = time.Second
	var out []byte
	var err error
	if script == dictateScript && p.Mic != "" {
		cmd.Stdin = nil
		var buf strings.Builder
		cmd.Stdout = &buf
		finish, e := startRecognizer(ctx, cmd, p)
		if e != nil {
			return "", e
		}
		err = cmd.Wait()
		if e = finish(); e != nil && ctx.Err() == nil {
			return "", e
		}
		out = []byte(buf.String())
	} else {
		out, err = cmd.Output()
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("voice timed out. Try a shorter phrase or type your request")
		}
		return "", ctx.Err()
	}
	if err != nil {
		var failed *exec.ExitError
		if errors.As(err, &failed) {
			switch failed.ExitCode() {
			case 10:
				return "", errors.New("Windows desktop speech components are unavailable")
			case 11:
				return "", errors.New("install a Windows speech recognition language pack under Settings > Time & language > Speech")
			case 12:
				return "", errors.New("check your default microphone and allow desktop apps to use it in Windows privacy settings")
			case 13:
				return "", errors.New("no speech recognized. Check your microphone and try again")
			case 14:
				return "", errors.New("check the Windows playback device and installed speech voices")
			}
		}
		return "", errors.New("speech is unavailable. Check that Windows PowerShell and desktop speech are enabled")
	}
	return string(out), nil
}

func listen(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	text, err := voiceProcess(ctx, dictateScript, "")
	text = strings.TrimSpace(text)
	if err == nil && text == "" {
		return "", errors.New("no speech recognized. Please try again")
	}
	return text, err
}

func speak(ctx context.Context, text string) error {
	r := []rune(strings.TrimSpace(text))
	if len(r) == 0 {
		return nil
	}
	if len(r) > 500 {
		part, _ := replySegment(string(r), false)
		r = []rune(part)
	}
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	_, err := voiceProcess(ctx, replyScript, string(r))
	return err
}

// Thread-scoped registration avoids keyboard hooks. The message pump sleeps
// until the shortcut fires or cancellation posts a private wake-up message.
func watchTalk(ctx context.Context, trigger func()) {
	_ = watchShortcut(ctx, 0x20, trigger)
}

func watchShortcut(ctx context.Context, key uint32, trigger func()) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := syscall.NewLazyDLL("user32.dll")
	const id = 0x4f44
	const hotkey = 0x0312
	const wake = 0x8000 + id
	const modifiers = 0x4000 | 0x0002 | 0x0001 // No repeat, Ctrl, Alt.
	var message struct {
		window         uintptr
		kind           uint32
		wParam, lParam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	// Force a message queue to exist before enabling the cancellation signal.
	user.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 0)
	ok, _, _ := user.NewProc("RegisterHotKey").Call(0, id, modifiers, uintptr(key))
	if ok == 0 {
		// Another program may own this shortcut. The button still works.
		return errors.New("keyboard shortcut already assigned")
	}
	defer user.NewProc("UnregisterHotKey").Call(0, id)
	tid, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId").Call()
	post := user.NewProc("PostThreadMessageW")
	stop := context.AfterFunc(ctx, func() { post.Call(tid, wake, 0, 0) })
	defer stop()
	next := user.NewProc("GetMessageW")
	for {
		r, _, _ := next.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(r) <= 0 || message.kind == wake {
			return ctx.Err()
		}
		if message.kind == hotkey && message.wParam == id && ctx.Err() == nil {
			trigger()
		}
	}
}
