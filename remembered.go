package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Only local island permissions can be restored. No endpoint, MCP, or live activity.
type rememberedAccess struct {
	Follow                           bool
	Mic, Input, Window, Qwen, Pixels bool
	Private                          string
	Mask                             []int
}

func accessFile() (string, error) {
	root, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(root) {
		return "", errors.New("Cannot locate your OpenDive settings")
	}
	return filepath.Join(root, "OpenDive", "island-access.json"), nil
}

func saveIslandAccess(p permissions, remember bool) error {
	path, err := accessFile()
	if err != nil {
		return err
	}
	if !remember {
		err = os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(rememberedAccess{p.follow, p.Mic, p.Input, p.Window, p.Text, p.Pixels, p.Private, p.Mask})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func (a *accessControl) restoreIslandAccess() {
	path, err := accessFile()
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	var v rememberedAccess
	if err != nil || len(data) > 8192 || json.Unmarshal(data, &v) != nil || !validMask(v.Mask) || v.Pixels && (!v.Window || !v.Qwen) {
		return
	}
	p := permissions{follow: v.Follow, Mic: v.Mic, Input: v.Input, Window: v.Window, Text: v.Qwen, Pixels: v.Pixels, Private: v.Private, Mask: v.Mask}
	if (p.Input || p.Window) && !a.safe(p) {
		return
	}
	g := &grantSet{permissions: p, session: true, remembered: true}
	if v.Qwen {
		g.destination = localQwen()
	}
	a.current.Store(g)
}
