package main

import (
	"errors"
	"os"
	"path/filepath"
)

// Only an explicit marker enables background mode. Never store voice,
// provider, window or session data in this preference.
func trayMarker() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "OpenDive", "close-to-tray"), nil
}

func trayPreference() bool {
	path, err := trayMarker()
	if err != nil {
		return false
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == 0
}

func persistTray(closeToTray, startAtLogin bool) error {
	path, err := trayMarker()
	if err != nil {
		return err
	}
	previous := trayStartup()
	if previous != startAtLogin {
		if err := setTrayStartup(startAtLogin); err != nil {
			return err
		}
	}
	if closeToTray {
		if !trayPreference() {
			err = os.MkdirAll(filepath.Dir(path), 0700)
			if err == nil {
				var f *os.File
				f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err == nil {
					err = f.Close()
				}
			}
		}
	} else if trayPreference() {
		err = os.Remove(path)
	}
	if err != nil {
		if previous != startAtLogin {
			_ = setTrayStartup(previous)
		}
		return errors.New("cannot update tray preferences")
	}
	return nil
}

func (s *service) trayStatus() string {
	if s.locked.Load() {
		return "Locked · Capture paused"
	}
	v := s.assistant.status()
	if v.Active {
		if v.Phase == "Stopping" {
			return "Stopping microphone"
		}
		return "Mic on · " + islandDestination(v.Vendor)
	}
	s.audio.mu.Lock()
	mic := s.audio.listening
	s.audio.mu.Unlock()
	label := "Mic off"
	if mic || s.hands.running() {
		label = "Mic on"
	}
	if s.watch.status().Active || s.link.active() {
		return label + " · External sharing enabled"
	}
	if s.stream.Status().Active {
		return label + " · Local capture"
	}
	if label == "Mic on" {
		return label
	}
	if s.resumeHint.Load() {
		return "Paused after lock · Click the mic to resume"
	}
	if v.Reply != "" {
		return "Mic off · Open console to check voice"
	}
	return label
}

func (s *service) openConsole() error {
	if s.island.alive() && !s.detached.Load() {
		s.island.restore()
		return nil
	}
	if s.launchUI == nil {
		return errors.New("console launcher unavailable")
	}
	return s.launchUI("http://" + s.host + "/#" + s.token)
}

func (s *service) trayAction(action string) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	switch action {
	case "show":
		s.revealBar.Store(true)
	case "lock":
		s.locked.Store(true)
		s.resumeHint.Store(true)
		s.openSettings.Store(false)
		s.stopLocked(true)
	case "unlock":
		if s.locked.Swap(false) {
			s.activity.mu.Lock()
			s.activity.pulse = "Paused after lock. Choose Start listening to resume."
			s.activity.mu.Unlock()
		}
	case "quit":
		if s.access != nil {
			s.access.current.Store(nil)
		}
		s.detached.Store(true)
		s.stopLocked(false)
		s.quit()
	case "pause":
		s.stopLocked(true)
	case "listen":
		if !s.trayAvailable.Load() || s.locked.Load() || (s.detached.Load() && !s.resident.Load()) || s.assistant.status().Active {
			return
		}
		// A tray click never restores keys or model consent from a closed page.
		if err := s.startVoice(request{RequireWake: s.barWake, LongPause: s.barPause, Mode: s.barMode}, true); err != nil {
			s.activity.mu.Lock()
			s.activity.pulse = err.Error()
			s.activity.mu.Unlock()
			_ = s.openConsole()
		}
	case "lost":
		s.trayAvailable.Store(false)
		s.closeToTray.Store(false)
		s.resident.Store(false)
		// The tray window also receives session lock notifications.
		// Do not accept new capture requests after its message loop dies.
		s.detached.Store(true)
		s.stopLocked(true)
		s.quit()
	case "open", "settings":
		if s.locked.Load() {
			return
		}
		if action == "settings" {
			s.stopLocked(true)
			s.openSettings.Store(true)
		}
		if err := s.openConsole(); err != nil {
			s.openSettings.Store(false)
		}
	}
}

// A busy launch must release its own mutex handle before waiting. Otherwise
// Retry keeps the old instance alive even after the user quits it.
func claimDesktop(background bool, acquire func() (func(), bool, error), reveal, retry func() bool) (func(), error) {
	for {
		release, busy, err := acquire()
		if err != nil {
			return nil, err
		}
		if !busy {
			return release, nil
		}
		release()
		if background || reveal() || !retry() {
			return nil, nil
		}
	}
}
