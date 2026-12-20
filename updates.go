package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Fill only through a reviewed release change (#15). Never fetch the trust
// anchor from the same channel as an archive or accept it from a client.
const publisherHex = ""
const releaseArchive = "OpenDive-Windows-x64.zip"
const releaseRepo = "NINJA-1029/OpenDive"
const archiveLimit = 96 << 20

var untrustedUpdate = errors.New("update unavailable: incomplete package or unverified publisher")
var cannotStage = errors.New("cannot prepare a separate folder. Check write access and existing versions")
var tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(?:-preview\.([1-9][0-9]{0,5}))?$`)

type version [4]int

func parseTag(tag string) (version, bool) {
	var v version
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return v, false
	}
	for i, x := range m[1:] {
		if x == "" {
			v[i] = 1000000
		} else {
			v[i], _ = strconv.Atoi(x)
		}
	}
	return v, true
}
func (v version) newer(old version) bool {
	for i, n := range v {
		if n != old[i] {
			return n > old[i]
		}
	}
	return false
}

type publishedRelease struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Body              string
	Assets            []struct{ Name string }
}
type updateInfo struct {
	Installed, Channel, Latest, Notes, Status string
	CanStage                                  bool
}

func installedVersion() string { return fmt.Sprint(mcpIdentity()["version"]) }
func latestRelease(list []publishedRelease, preview bool) updateInfo {
	info := updateInfo{Installed: installedVersion(), Channel: "Stable", Status: "No matching release published."}
	if preview {
		info.Channel = "Stable and preview"
	}
	var best version
	var complete bool
	for _, r := range list {
		v, ok := parseTag(r.Tag)
		if !ok || r.Draft || r.Prerelease != strings.Contains(r.Tag, "-preview.") || r.Prerelease && !preview || !v.newer(best) {
			continue
		}
		best = v
		info.Latest = r.Tag
		notes := []rune(r.Body)
		info.Notes = string(notes[:min(len(notes), 4000)])
		archive, signature := false, false
		for _, a := range r.Assets {
			archive = archive || a.Name == releaseArchive
			signature = signature || a.Name == releaseArchive+".sig"
		}
		complete = archive && signature
	}
	installed, ok := parseTag("v" + info.Installed)
	if !ok || info.Latest == "" {
		return info
	}
	// This tree is a preview of the installed numeric version.
	installed[3] = 0
	switch {
	case !best.newer(installed):
		info.Status = "No newer release on this channel."
	case !complete:
		info.Status = "Missing archive or signature. Update blocked."
	case len(publisherHex) != ed25519.PublicKeySize*2:
		info.Status = "Publisher key not configured. Update blocked."
	default:
		info.CanStage = true
		info.Status = "Update available. Verify before switching."
	}
	return info
}

func releaseBytes(ctx context.Context, address string, maxBytes int64) ([]byte, error) {
	client := http.Client{Timeout: 45 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || r.URL.Scheme != "https" || r.URL.Host != "release-assets.githubusercontent.com" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, untrustedUpdate
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("release service unavailable. Keep using this copy offline")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("release check failed. Try again later")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return nil, untrustedUpdate
	}
	return data, nil
}
func checkRelease(ctx context.Context, preview bool) (updateInfo, error) {
	data, err := releaseBytes(ctx, "https://api.github.com/repos/"+releaseRepo+"/releases?per_page=100", 4<<20)
	if err != nil {
		return updateInfo{}, err
	}
	var releases []publishedRelease
	if json.Unmarshal(data, &releases) != nil {
		return updateInfo{}, untrustedUpdate
	}
	return latestRelease(releases, preview), nil
}
func stageRelease(ctx context.Context, r request) (any, error) {
	info, err := checkRelease(ctx, r.Enabled)
	if err != nil {
		return nil, err
	}
	if !info.CanStage || r.ID != info.Latest {
		return nil, untrustedUpdate
	}
	key, err := hex.DecodeString(publisherHex)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, untrustedUpdate
	}
	address := "https://github.com/" + releaseRepo + "/releases/download/" + info.Latest + "/" + releaseArchive
	signature, err := releaseBytes(ctx, address+".sig", ed25519.SignatureSize)
	if err != nil {
		return nil, err
	}
	data, err := releaseBytes(ctx, address, archiveLimit)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, cannotStage
	}
	return struct{}{}, stageVerified(ctx, filepath.Dir(exe), info.Latest, data, signature, key)
}
func signedDigest(tag string, data []byte) []byte {
	return []byte(fmt.Sprintf("OpenDive Windows x64\n%s\n%x\n", tag, sha256.Sum256(data)))
}

// The old directory is never written. Only expose a complete sibling build
// after verification. The running instance must exit before the user launches it.
func stageVerified(ctx context.Context, root, tag string, data, signature []byte, key ed25519.PublicKey) error {
	if _, valid := parseTag(tag); !valid || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, signedDigest(tag, data), signature) {
		return untrustedUpdate
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 4 {
		return untrustedUpdate
	}
	// Index archive entries for lookup only. Output paths come exclusively
	// from the package layout below, even for a correctly signed archive.
	entries := make(map[string]*zip.File, len(z.File))
	for _, entry := range z.File {
		if entries[entry.Name] != nil {
			return untrustedUpdate
		}
		entries[entry.Name] = entry
	}
	dest := filepath.Join(root, "OpenDive-"+tag)
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return cannotStage
	}
	tmp, err := os.MkdirTemp(root, ".opendive-stage-")
	if err != nil {
		return cannotStage
	}
	defer os.RemoveAll(tmp)
	var total uint64
	for _, name := range []string{"OpenDive.exe", "README.md", "Go-LICENSE.txt", "SHA256SUMS.txt"} {
		f := entries[name]
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f == nil || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > archiveLimit-total {
			return untrustedUpdate
		}
		total += f.UncompressedSize64

		input, err := f.Open()
		if err != nil {
			return untrustedUpdate
		}
		content, err := io.ReadAll(io.LimitReader(input, int64(f.UncompressedSize64)+1))
		input.Close()
		if err != nil || len(content) != int(f.UncompressedSize64) {
			return untrustedUpdate
		}
		if name == "OpenDive.exe" && !bytes.HasPrefix(content, []byte("MZ")) {
			return untrustedUpdate
		}
		if os.WriteFile(filepath.Join(tmp, name), content, 0600) != nil {
			return cannotStage
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if os.Rename(tmp, dest) != nil {
		return cannotStage
	}
	return nil
}
