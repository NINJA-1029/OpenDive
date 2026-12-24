package main

import (
	"strings"
	"testing"
)

func TestDesktopCLIAppGate(t *testing.T) {
	for _, v := range []string{"", "0", "true", "1"} {
		t.Setenv("OPENDIVE_ENABLE_CLI", v)
		for _, app := range []string{"cmd.exe", "powershell.exe", "pwsh.exe", "windowsterminal.exe", "conhost.exe", "CMD.EXE"} {
			if desktopBlockedApp(app) != (v != "1") {
				t.Errorf("wrong terminal gate for %s, %q", app, v)
			}
		}
		for _, app := range []string{"regedit.exe", "credentialuibroker.exe", "consent.exe"} {
			if !desktopBlockedApp(app) {
				t.Errorf("protected app allowed: %s", app)
			}
		}
		if desktopBlockedApp("notepad.exe") {
			t.Error("ordinary app blocked")
		}
	}
}
func TestDesktopCLIRules(t *testing.T) {
	for _, v := range []string{"", "1"} {
		t.Setenv("OPENDIVE_ENABLE_CLI", v)
		rules := desktopRules()
		if strings.Contains(rules, "Never run commands, use a terminal, ") != (v != "1") {
			t.Errorf("default restriction mismatch: %q", v)
		}
		if strings.Contains(rules, "Use a terminal only when the user explicitly requests CLI work.") != (v == "1") {
			t.Errorf("CLI instruction mismatch: %q", v)
		}
		if !strings.Contains(rules, "change security settings") {
			t.Error("security settings restriction missing")
		}
	}
}
