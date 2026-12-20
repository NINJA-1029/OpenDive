//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
)

// Local UI and protocol development on non-Windows hosts. Never emulate a successful input.
var unavailable = errors.New("this feature needs Windows")

func initDesktop()                                          {}
func listWindows() ([]Window, error)                        { return []Window{}, nil }
func perform(context.Context, string, string, Action) error { return unavailable }
func capture(context.Context, string) ([]byte, error)       { return nil, unavailable }
func escapeDown() bool                                      { return false }
func listen(context.Context) (string, error)                { return "", unavailable }
func speak(context.Context, string) error                   { return unavailable }
func watchTalk(context.Context, func())                     {}
func openUI(url string) error                               { fmt.Println(url); return nil }
func showError(m string)                                    { fmt.Println(m) }

type islandHost struct{}

func (*islandHost) run(context.Context, *service) {}
func (*islandHost) minimize(string) error         { return unavailable }
func (*islandHost) alive() bool                   { return false }

func (*islandHost) bind(string) error { return unavailable }

func (*islandHost) restore() {}
func islandDestination(vendor string) string {
	if vendor == "offline" || vendor == "" {
		return "Commands only"
	}
	return "Model enabled"
}
