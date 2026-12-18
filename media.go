package main

import "errors"

// mediaDecision accepts only directional requests. An empty operation with
// no error means the current player is already in the requested state.
func mediaDecision(key, state string, canPlay, canPause bool) (string, error) {
	switch state {
	case "Playing":
		if key == "play" {
			return "", nil
		}
		if key == "pause" && canPause {
			return key, nil
		}
	case "Paused", "Stopped":
		if key == "pause" {
			return "", nil
		}
		if key == "play" && canPlay {
			return key, nil
		}
	default:
		return "", errors.New("no player with a known playback state")
	}
	return "", errors.New("unsupported playback operation")
}
