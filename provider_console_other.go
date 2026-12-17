//go:build !windows

package main

import "os/exec"

func hideVisionConsole(*exec.Cmd) {}
