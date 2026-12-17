//go:build !windows

package main

import "context"

func continuousSpeech(ctx context.Context, _ func(string)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return unavailable
}
func watchPushToTalk(context.Context, *service) {}
