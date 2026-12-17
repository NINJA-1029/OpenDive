package main

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

var builtInProgram = map[string]string{
	"notepad":      "System32\\notepad.exe",
	"explorer":     "explorer.exe",
	"calculator":   "System32\\calc.exe",
	"paint":        "System32\\mspaint.exe",
	"task manager": "System32\\Taskmgr.exe",
}

func validOpenTarget(s string) bool {
	if _, ok := builtInProgram[s]; ok {
		return true
	}
	switch s {
	case "settings", "clock", "desktop", "pictures", "documents", "downloads":
		return true
	}
	return webTarget(s)
}

// Only literal HTTPS links with an unambiguous host enter the browser path.
// User-supplied protocol handlers, local paths and credentials never do.
func webTarget(s string) bool {
	if len(s) > 2048 || !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "\\\"<>|") ||
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Opaque != "" || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	if raw, err := url.PathUnescape(s); err != nil || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.IsPrivate() && (!strings.HasPrefix(u.Host, "[") || ip.Is6())
	}
	if len(host) > 253 || !strings.Contains(host, ".") || strings.ContainsAny(u.Host, "[]") ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	tld := host[strings.LastIndexByte(host, '.')+1:]
	// Reject shorthand numeric hostnames interpreted as IP literals by browsers.
	return tld[0] >= 'a' && tld[0] <= 'z'
}
