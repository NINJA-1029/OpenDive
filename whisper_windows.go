package main

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

func init() {
	prepareWhisper = func(cmd *exec.Cmd) {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	}
}

func islandSpeech(ctx context.Context, event func(string, string)) error {
	dir, exe, err := whisperFiles()
	if err != nil {
		return err
	}
	name := choices().Mic
	err = liveWhisper(ctx, func(ctx context.Context, accept func([]byte) error) error {
		return sampleInput(ctx, name, accept)
	}, func(ctx context.Context, pcm []byte) whisperResult {
		return decodeWhisper(ctx, dir, exe, pcm)
	}, event)
	if errors.Is(err, micMissing) {
		return errors.New("Cannot open the mic. Check Windows desktop mic access or choose another input.")
	}
	return err
}
