//go:build !windows

package main

import "context"

func annotate(ctx context.Context, id string, a Action) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return unavailable
}
