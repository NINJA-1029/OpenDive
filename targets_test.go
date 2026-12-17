package main

import (
	"strings"
	"testing"
)

func TestOpenTargets(t *testing.T) {
	for _, input := range []string{"notepad", "calculator", "explorer", "paint", "settings", "task manager", "clock", "desktop", "documents", "downloads", "pictures", "https://example.org/CaseSensitive?a=hello%20world&b=2#A", "https://app.example.com:8443", "https://[2001:db8::10]/test", "https://www.example.net/தமிழ்"} {
		if !validOpenTarget(input) {
			t.Errorf("rejected %q", input)
		}
	}
	for _, input := range []string{"", "cmd", "explorer /s", "notepad.exe", "task manager.exe", "ms-clock:", "ms-settings:", "shell:downloads", "file:///tmp", "javascript:alert()", "example.org", "https:example.org", "http://example.org", "https:///a", "https://bad..domain", "https://-bad.example", "https://invalid_.org", "https://user:pw@example.com", "https://@example.org", "https://example.org:", "https://example.org:0", "https://example.org:70901", "https://localhost", "https://127.1", "https://10.0.0.1", "https://[::1]", "https://[::ffff:127.0.0.1]", "https://[example.org]", "https://example.org/\\foo", "https://example.org/%0A", "https://example.org/a b", "https://example.org/\"", "https://example.org/a\u202eb", "https://example.org/" + strings.Repeat("x", 2050)} {
		if validOpenTarget(input) {
			t.Errorf("accepted %q", input)
		}
	}
}
