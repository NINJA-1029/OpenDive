package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestMediaProcessProtocol(t *testing.T) {
	// Check WinRT loading and parse the session code without executing it.
	// The pipe uses synthetic players, leaving system playback untouched.
	prefix, session, ok := strings.Cut(mediaScript, "$manager = ")
	if !ok {
		t.Fatal("cannot isolate media session access")
	}
	setup := prefix + "if (!$asTask -or !$managerType) { exit 1 }\nfunction CheckScript {\n$manager = " + session + "\n}\n"
	for _, tc := range []struct {
		key, response, expected string
		fail                    bool
	}{
		{"pause", "Playing|False|True", "pause", false},
		{"play", "Paused|True|False", "play", false},
		{"pause", "Paused|True|False", "", false},
		{"play", "missing", "", true},
		{"pause", "Playing|True|True", "reject", true},
	} {
		t.Run(tc.key+"_"+tc.response+"_"+tc.expected, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			script := setup + fmt.Sprintf(`
[Console]::WriteLine('%s')
[Console]::Out.Flush()
$op = [Console]::ReadLine()
if ([string]$op -cne '%s') { exit 1 }
`, tc.response, tc.expected)
			if err := runMedia(ctx, tc.key, script); (err != nil) != tc.fail || ctx.Err() != nil {
				t.Fatalf("unexpected media result %v, context %v", err, ctx.Err())
			}
		})
	}
}
