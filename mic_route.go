package main

import "strings"

const waveMapper = 0xffffffff

type micRoute struct {
	id             uintptr
	name, endpoint string
	headset        bool
}

// Only consider recording endpoints. Output-only headphones never displace
// the default mic. Prefer the Windows choice when several headsets are active.
func chooseRoute(devices []micRoute, preferred uintptr) micRoute {
	fallback := micRoute{id: waveMapper}
	var best micRoute
	for _, d := range devices {
		if d.name == "" {
			continue
		}
		if d.id == preferred {
			fallback = d
			fallback.id = waveMapper
		}
		name := strings.ToLower(d.name)
		for _, hint := range []string{"headset", "headphone", "hands-free", "hands free", "handsfree", "bluetooth", "earbud", "airpods", "earphone", "earpiece"} {
			if strings.Contains(name, hint) {
				d.headset = true
				break
			}
		}
		if !d.headset {
			continue
		}
		if d.id == preferred {
			return d
		}
		if !best.headset {
			best = d
		}
	}
	if best.headset {
		return best
	}
	return fallback
}
