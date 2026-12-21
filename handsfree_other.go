//go:build !windows

package main

import "context"

func speechSettings(context.Context, request) (any, error) { return nil, unavailable }
func continuousSpeech(ctx context.Context, _ func(string)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return unavailable
}
func watchPushToTalk(context.Context, *service) {}

func conversationSpeech(context.Context, func(string, string)) error { return unavailable }
func (*islandHost) voiceFocus() voiceFocus                           { return voiceFocus{} }
func voiceAction(context.Context, Action, voiceFocus) error          { return unavailable }

func newPlayback(parent context.Context) (func(context.Context, string) error, <-chan struct{}) {
	return speak, parent.Done()
}
func islandSpeech(ctx context.Context, event func(string, string)) error { return unavailable }

func consoleWhisper(ctx context.Context, event func(string, string)) error { return unavailable }
