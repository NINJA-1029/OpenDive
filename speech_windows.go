package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Only the running desktop process retains these choices. Never interpolate
// device names or voice names into a PowerShell command.
type speechOptions struct{ Mic, Language, Voice string }

var selectedSpeech atomic.Pointer[speechOptions]

func choices() speechOptions {
	if p := selectedSpeech.Load(); p != nil {
		return *p
	}
	return speechOptions{}
}
func speechEnv(p speechOptions) []string {
	return append(os.Environ(), "OD_LANGUAGE="+p.Language, "OD_VOICE="+p.Voice, "OD_MIC="+p.Mic)
}

const inventoryScript = speechSetup + `
$v=[System.Speech.Synthesis.SpeechSynthesizer]::new()
try {
 $languages=@([System.Speech.Recognition.SpeechRecognitionEngine]::InstalledRecognizers() | ForEach-Object {$_.Culture.Name} | Sort-Object -Unique)
 $voices=@($v.GetInstalledVoices() | Where-Object {$_.Enabled} | ForEach-Object {$_.VoiceInfo.Name})
 $data=ConvertTo-Json -Compress -InputObject @{Language=$languages; Voice=$voices}
 [Console]::OpenStandardOutput().Write([Text.Encoding]::UTF8.GetBytes($data),0,[Text.Encoding]::UTF8.GetByteCount($data))
} finally {$v.Dispose()}
`

type inventory struct{ Mic, Language, Voice []string }

var micMissing = errors.New("selected input unavailable or ambiguous. Reconnect it or choose a microphone in Settings")

func inputs(api *syscall.LazyDLL) []string {
	n, _, _ := api.NewProc("waveInGetNumDevs").Call()
	names := make([]string, n)
	for i := range names {
		var caps struct {
			Manufacturer, Product uint16
			Version               uint32
			Name                  [32]uint16
			Formats               uint32
			Channels, Reserved    uint16
		}
		if ok, _, _ := api.NewProc("waveInGetDevCapsW").Call(uintptr(i), uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps)); ok == 0 {
			names[i] = syscall.UTF16ToString(caps.Name[:])
		}
	}
	return names
}
func inputID(names []string, name string) (uintptr, error) {
	if name == "" {
		return 0xffffffff, nil
	}
	found := -1
	for i, s := range names {
		if s == name {
			if found >= 0 {
				return 0, micMissing
			}
			found = i
		}
	}
	if found < 0 {
		return 0, micMissing
	}
	return uintptr(found), nil
}
func audioAPI() (*syscall.LazyDLL, error) {
	dir, err := speechSystemDir()
	if err != nil {
		return nil, err
	}
	api := syscall.NewLazyDLL(filepath.Join(dir, "winmm.dll"))
	if err := api.Load(); err != nil {
		return nil, micMissing
	}
	return api, nil
}

func speechSettings(ctx context.Context, r request) (any, error) {
	ctx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	p := speechOptions{r.ID, r.Mode, r.Text}
	if r.Goal == "meter" {
		level := 0
		meter, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
		defer cancel()
		err := sampleInput(meter, p.Mic, func(b []byte) error {
			for len(b) >= 2 {
				v := int(int16(uint16(b[0]) | uint16(b[1])<<8))
				level = max(level, v, -v)
				b = b[2:]
			}
			return nil
		})
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return map[string]int{"level": level}, nil
	}
	var list inventory
	raw, err := voiceProcess(ctx, inventoryScript, "")
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil, errors.New("refresh Windows speech devices")
	}
	api, err := audioAPI()
	if err != nil {
		return nil, err
	}
	defer syscall.FreeLibrary(syscall.Handle(api.Handle()))
	list.Mic = inputs(api)
	if r.Goal == "list" {
		return list, nil
	}
	if _, err = inputID(list.Mic, p.Mic); err != nil {
		return nil, err
	}
	for name, values := range map[string][]string{"language": list.Language, "voice": list.Voice} {
		wanted := p.Language
		if name == "voice" {
			wanted = p.Voice
		}
		if wanted != "" && !slices.Contains(values, wanted) {
			return nil, errors.New("selected " + name + " unavailable. Refresh or install it in Windows Speech settings")
		}
	}
	if r.Goal == "test" {
		_, err = voiceProcessWith(ctx, replyScript, "OpenDive playback test.", p)
		return struct{}{}, err
	}
	if r.Goal != "apply" {
		return nil, errors.New("unknown audio setting")
	}
	selectedSpeech.Store(&p)
	return struct{}{}, nil
}

// Stream 50 ms buffers directly to the recognizer or peak meter. No files,
// recording history or automatic reopening on a different input.
func sampleInput(ctx context.Context, name string, consume func([]byte) error) error {
	api, err := audioAPI()
	if err != nil {
		return err
	}
	defer syscall.FreeLibrary(syscall.Handle(api.Handle()))
	id, err := inputID(inputs(api), name)
	if err != nil {
		return err
	}
	return sampleDevice(ctx, api, id, consume)
}
func sampleDevice(ctx context.Context, api *syscall.LazyDLL, id uintptr, consume func([]byte) error) error {
	format := pcmFormat{encoding: 1, channels: 1, rate: 16000, byteRate: 32000, alignment: 2, bits: 16}
	var h uintptr
	if code, _, _ := api.NewProc("waveInOpen").Call(uintptr(unsafe.Pointer(&h)), id, uintptr(unsafe.Pointer(&format)), 0, 0, 0); code != 0 {
		return micMissing
	}
	defer api.NewProc("waveInClose").Call(h)
	var storage [8][1600]byte
	var headers [8]waveBuffer
	var pins runtime.Pinner
	pins.Pin(&storage)
	pins.Pin(&headers)
	defer pins.Unpin()
	call := func(op string, i int) uintptr {
		code, _, _ := api.NewProc(op).Call(h, uintptr(unsafe.Pointer(&headers[i])), unsafe.Sizeof(headers[i]))
		return code
	}
	prepared := 0
	defer func() {
		api.NewProc("waveInReset").Call(h)
		for i := 0; i < prepared; i++ {
			call("waveInUnprepareHeader", i)
		}
	}()
	for i := range headers {
		headers[i] = waveBuffer{data: &storage[i][0], size: uint32(len(storage[i]))}
		if call("waveInPrepareHeader", i) != 0 {
			return micMissing
		}
		prepared++
		if call("waveInAddBuffer", i) != 0 {
			return micMissing
		}
	}
	if code, _, _ := api.NewProc("waveInStart").Call(h); code != 0 {
		return micMissing
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	last := time.Now()
	for i := 0; ; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if time.Since(last) > 2*time.Second {
			return micMissing
		}
		if atomic.LoadUint32(&headers[i].flags)&1 == 0 {
			continue
		}
		n := headers[i].recorded
		if n == 0 || n > headers[i].size {
			return micMissing
		}
		if err := consume(storage[i][:n]); err != nil {
			return err
		}
		if call("waveInAddBuffer", i) != 0 {
			return micMissing
		}
		i = (i + 1) % len(headers)
		last = time.Now()
	}
}

const connectInput = `
 if ($env:OD_MIC) {
   $format=[System.Speech.AudioFormat.SpeechAudioFormatInfo]::new(16000,[System.Speech.AudioFormat.AudioBitsPerSample]::Sixteen,[System.Speech.AudioFormat.AudioChannel]::Mono)
   $engine.SetInputToAudioStream([Console]::OpenStandardInput(),$format)
 } else { $engine.SetInputToDefaultAudioDevice() }
`

func startRecognizer(ctx context.Context, cmd *exec.Cmd, p speechOptions) (func() error, error) {
	cmd.Env = append(speechEnv(p), "OPENDIVE_PARENT="+strconv.Itoa(os.Getpid()))
	if p.Mic == "" {
		return func() error { return nil }, cmd.Start()
	}
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		pipe.Close()
		return nil, err
	}
	stream, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		defer pipe.Close()
		err := sampleInput(stream, p.Mic, func(b []byte) error { _, err := pipe.Write(b); return err })
		if errors.Is(err, micMissing) {
			_ = cmd.Process.Kill()
		}
		done <- err
	}()
	return func() error {
		cancel()
		err := <-done
		if errors.Is(err, micMissing) {
			return err
		}
		return nil
	}, nil
}

func init() {
	supportedEditor = func(f voiceFocus) bool {
		if !f.matches(foregroundFocus()) || protectedEdit(f.control) {
			return false
		}
		t, err := inspectWindowFrame(f.window)
		if err != nil || !strings.EqualFold(t.App, "notepad.exe") {
			return false
		}
		var class [128]uint16
		winUI.NewProc("GetClassNameW").Call(f.control, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		name := strings.ToLower(syscall.UTF16ToString(class[:]))
		return name == "edit" || strings.HasPrefix(name, "richedit")
	}
}
