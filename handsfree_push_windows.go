package main

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type waveBuffer struct {
	data           *byte
	size, recorded uint32
	user           uintptr
	flags, loops   uint32
	next, reserved uintptr
}

type pcmFormat struct {
	encoding, channels     uint16
	rate, byteRate         uint32
	alignment, bits, extra uint16
}

// Capture directly while the keys are held. Releasing the shortcut closes
// the device before decoding starts, so startup latency cannot clip speech.
func holdSpeech(ctx context.Context, released <-chan struct{}) (string, error) {
	pcm, err := captureHold(ctx, released)
	if err != nil {
		return "", err
	}
	if len(pcm) < 3200 {
		return "", errors.New("hold Ctrl+Alt+V while speaking, then release the keys")
	}
	if bundledWhisper == "yes" {
		dir, exe, err := whisperFiles()
		if err != nil {
			return "", err
		}
		r := decodeWhisper(ctx, dir, exe, pcm)
		if r.err != nil {
			return "", r.err
		}
		if r.kind != "final" {
			return "", errors.New("no clear speech detected. Hold the keys and try again")
		}
		return r.text, nil
	}
	decode, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return voiceProcess(decode, heldScript, string(monoWave(pcm)))
}

func captureHold(ctx context.Context, released <-chan struct{}) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-released:
		return nil, nil
	default:
	}
	dir, err := speechSystemDir()
	if err != nil {
		return nil, err
	}
	api := syscall.NewLazyDLL(filepath.Join(dir, "winmm.dll"))
	if api.Load() != nil {
		return nil, errors.New("Windows audio services are unavailable")
	}
	defer syscall.FreeLibrary(syscall.Handle(api.Handle()))
	format := pcmFormat{encoding: 1, channels: 1, rate: 16000, byteRate: 32000, alignment: 2, bits: 16}
	var h uintptr
	badMic := errors.New("check the Windows default microphone and desktop recording permissions")
	id, err := inputID(inputs(api), choices().Mic)
	if err != nil {
		return nil, err
	}
	code, _, _ := api.NewProc("waveInOpen").Call(uintptr(unsafe.Pointer(&h)), id, uintptr(unsafe.Pointer(&format)), 0, 0, 0)
	if code != 0 {
		return nil, badMic
	}
	closeDevice := api.NewProc("waveInClose")
	// WinMM retains both pointers until waveInReset and unprepare complete.
	buf := make([]byte, 25*32000)
	header := &waveBuffer{data: &buf[0], size: uint32(len(buf))}
	var pinned runtime.Pinner
	pinned.Pin(&buf[0])
	pinned.Pin(header)
	defer pinned.Unpin()
	defer closeDevice.Call(h)
	headerCall := func(name string) uintptr {
		code, _, _ := api.NewProc(name).Call(h, uintptr(unsafe.Pointer(header)), unsafe.Sizeof(*header))
		return code
	}
	if headerCall("waveInPrepareHeader") != 0 {
		return nil, badMic
	}
	defer headerCall("waveInUnprepareHeader")
	if headerCall("waveInAddBuffer") != 0 {
		return nil, badMic
	}
	// A user might have released the shortcut while Windows opened the device.
	select {
	case <-ctx.Done():
		api.NewProc("waveInReset").Call(h)
		return nil, ctx.Err()
	case <-released:
		api.NewProc("waveInReset").Call(h)
		return nil, nil
	default:
	}
	start, _, _ := api.NewProc("waveInStart").Call(h)
	if start == 0 {
		select {
		case <-ctx.Done():
		case <-released:
		case <-time.After(25 * time.Second):
		}
	}
	reset, _, _ := api.NewProc("waveInReset").Call(h)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if start != 0 || reset != 0 || header.recorded > header.size {
		return nil, badMic
	}
	return buf[:header.recorded&^1], nil
}

func watchPush(ctx context.Context, vk uint32, start, release func()) error {
	return watchShortcut(ctx, vk, func() {
		held := func() bool { return downNow(0x11) && downNow(0x12) && downNow(uintptr(vk)) }
		if !held() {
			return
		}
		start()
		defer release()
		poll := time.NewTicker(12 * time.Millisecond)
		defer poll.Stop()
		for held() {
			select {
			case <-ctx.Done():
				return
			case <-poll.C:
			}
		}
	})
}

func watchPushToTalk(ctx context.Context, s *service) {
	var release chan struct{}
	begin := func() {
		epoch := s.stopEpoch.Load()
		s.startMu.Lock()
		defer s.startMu.Unlock()
		if !s.access.read().Mic || epoch != s.stopEpoch.Load() || ctx.Err() != nil || s.locked.Load() || s.detached.Load() || time.Now().Unix()-s.last.Load() >= 8 || s.hands.running() || s.assistant.status().Active {
			return
		}
		a := &s.audio
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.listening {
			return
		}
		if a.cancel != nil {
			a.cancel()
		}
		child, cancel := context.WithCancel(ctx)
		a.generation++
		a.cancel = cancel
		a.listening = true
		a.problem, a.transcript = "", ""
		release = make(chan struct{})
		finish := a.workers.begin()
		s.wakeMonitor()
		go func(gen int, latch <-chan struct{}) {
			defer finish()
			defer cancel()
			text, err := holdSpeech(child, latch)
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.generation != gen {
				return
			}
			a.cancel = nil
			a.listening = false
			if err != nil {
				a.problem = err.Error()
			} else {
				a.transcript = text
			}
		}(a.generation, release)
	}
	end := func() {
		if release != nil {
			close(release)
			release = nil
		}
	}
	_ = watchPush(ctx, 0x56, begin, end)
}
