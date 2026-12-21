package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

func init() {
	prepareWhisper = func(cmd *exec.Cmd) {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	}
}

// The dashboard honors the selected input. The island keeps its own
// headset routing and discards a partial utterance on device changes.
func consoleWhisper(ctx context.Context, event func(string, string)) error {
	dir, exe, err := whisperFiles()
	if err != nil {
		return err
	}
	mic := choices().Mic
	return liveWhisper(ctx, func(ctx context.Context, accept func([]byte) error) error {
		return sampleInput(ctx, mic, accept)
	}, func(ctx context.Context, pcm []byte) whisperResult {
		return decodeWhisper(ctx, dir, exe, pcm)
	}, event)
}

func islandSpeech(ctx context.Context, event func(string, string)) error {
	dir, exe, err := whisperFiles()
	if err != nil {
		return err
	}
	api, err := audioAPI()
	if err != nil {
		return err
	}
	defer syscall.FreeLibrary(syscall.Handle(api.Handle()))
	var failed micRoute
	var retry time.Time
	for ctx.Err() == nil {
		target := autoInput(api)
		if target == failed && time.Now().Before(retry) {
			target = micRoute{id: waveMapper}
		}
		next := time.Now().Add(time.Second)
		err = liveWhisper(ctx, func(ctx context.Context, accept func([]byte) error) error {
			return sampleDevice(ctx, api, target.id, func(b []byte) error {
				if !time.Now().Before(next) {
					next = time.Now().Add(time.Second)
					now := autoInput(api)
					if now == failed && time.Now().Before(retry) {
						now = micRoute{id: waveMapper}
					}
					if now != target {
						return changedMic
					}
				}
				return accept(b)
			})
		}, func(ctx context.Context, pcm []byte) whisperResult {
			return decodeWhisper(ctx, dir, exe, pcm)
		}, event)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, micMissing) {
			if target.headset {
				failed, retry = target, time.Now().Add(10*time.Second)
			} else if autoInput(api) == target || target.name == "" {
				return errors.New("Cannot open the mic. Check Windows microphone access and default input.")
			}
		} else if !errors.Is(err, changedMic) {
			return err
		}
		// A fresh gate and worker ensure two devices never contribute to a command.
		event("empty", "")
	}
	return ctx.Err()
}

var changedMic = errors.New("audio route changed")

func autoInput(api *syscall.LazyDLL) micRoute {
	msg := api.NewProc("waveInMessage")
	var preferred, flags uint32
	if code, _, _ := msg.Call(waveMapper, 0x2015, uintptr(unsafe.Pointer(&preferred)), uintptr(unsafe.Pointer(&flags))); code != 0 {
		preferred = waveMapper
	}
	var devices []micRoute
	for i, name := range inputs(api) {
		d := micRoute{id: uintptr(i), name: name}
		// DRV_QUERYFUNCTIONINSTANCEID associates this WinMM id with its capture endpoint.
		var id [512]uint16
		if code, _, _ := msg.Call(d.id, 0x811, uintptr(unsafe.Pointer(&id[0])), unsafe.Sizeof(id)); code == 0 {
			d.endpoint = syscall.UTF16ToString(id[:])
			if k := strings.LastIndex(d.endpoint, "{"); k >= 0 && len(d.endpoint)-k == 38 {
				key, e := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\MMDevices\Audio\Capture\`+d.endpoint[k:]+`\Properties`, registry.QUERY_VALUE)
				if e == nil {
					// PKEY_AudioEndpoint_FormFactor = Headset. Use the full friendly name
					// as a fallback for drivers reporting a generic microphone.
					form, _, _ := key.GetIntegerValue("{1da5d803-d492-4edd-8c23-e0c0ffee7f0e},0")
					d.headset = form == 5
					if full, _, _ := key.GetStringValue("{a45c254e-df1c-4efd-8020-67d146a850e0},14"); full != "" {
						d.name = full
					}
					key.Close()
				}
			}
		}
		devices = append(devices, d)
	}
	return chooseRoute(devices, uintptr(preferred))
}
