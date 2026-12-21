package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

func init() {
	installRuntime = ensureOllamaWindows
	restartRuntime = func(ctx context.Context) error {
		err := checkOllama(ctx, localSpeechClient)
		if errors.Is(err, errOllamaOffline) {
			if exe := installedOllama(); exe != "" {
				return startInstalled(ctx, exe, func(string, string) {})
			}
		}
		return err
	}
}

func installedOllama() string {
	var paths []string
	if base, err := os.UserCacheDir(); err == nil {
		paths = append(paths, filepath.Join(base, "Programs", "Ollama"))
	}
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		key, err := registry.OpenKey(root, `Software\Microsoft\Windows\CurrentVersion\Uninstall\{44E83376-CE68-45EB-8FC1-393500EB558C}_is1`, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err == nil {
			path, _, _ := key.GetStringValue("InstallLocation")
			key.Close()
			paths = append(paths, path)
		}
	}
	for _, path := range paths {
		exe := filepath.Join(path, "ollama.exe")
		if !filepath.IsAbs(exe) || len(filepath.VolumeName(exe)) != 2 {
			continue
		}
		if f, err := os.Stat(exe); err == nil && f.Mode().IsRegular() {
			return exe
		}
	}
	return ""
}

func ensureOllamaWindows(ctx context.Context, report reportSetup) error {
	exe := installedOllama()
	if exe != "" {
		return startInstalled(ctx, exe, report)
	}
	dir, err := os.MkdirTemp("", "OpenDive-setup-")
	if err != nil {
		return errors.New("Cannot open temporary storage.")
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "OllamaSetup.exe")
	if err = fetchInstaller(ctx, path, report); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err = checkOllama(ctx, localSpeechClient); !errors.Is(err, errOllamaOffline) {
		if errors.Is(err, errModelMissing) {
			return nil
		}
		return err
	}
	if installedOllama() == "" {
		report("Installing", "Installing Ollama. Pause takes effect after installation.")
		// Allow the installer to finish safely once started.
		cmd := exec.Command(path, "/VERYSILENT", "/SP-", "/NORESTART", "/SUPPRESSMSGBOXES")
		cmd.Dir = dir
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if cmd.Run() != nil {
			return errors.New("Windows could not install Ollama. Check disk space and retry.")
		}
	}
	exe = installedOllama()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return startInstalled(ctx, exe, report)
}
func startInstalled(ctx context.Context, exe string, report reportSetup) error {
	report("Starting", "Waiting for the local Ollama server…")
	for i := 0; i < 60; i++ {
		err := checkOllama(ctx, localSpeechClient)
		if err == nil || errors.Is(err, errModelMissing) {
			return err
		}
		if !errors.Is(err, errOllamaOffline) {
			return err
		}
		if i == 5 && exe != "" && ctx.Err() == nil {
			cmd := exec.Command(exe, "serve")
			cmd.Dir = filepath.Dir(exe)
			cmd.Env = append(os.Environ(), "OLLAMA_HOST=127.0.0.1:11434")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
			if cmd.Start() == nil {
				go func() { _ = cmd.Wait() }()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New("Ollama did not start on port 11434. Retry setup.")
}
