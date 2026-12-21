package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestAutoSetupSequence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		checks []error
		want   string
		fail   bool
	}{
		{"present", []error{nil}, "?", false},
		{"install", []error{errOllamaOffline, errModelMissing, nil}, "?i?p?", false},
		{"start", []error{errOllamaOffline, nil}, "?i?", false},
		{"pull", []error{errModelMissing, nil}, "?p?", false},
		{"missing after pull", []error{errModelMissing, errModelMissing}, "?p?", true},
		{"bad server", []error{errors.New("invalid")}, "?", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var order string
			deps := setupDeps{
				tags:    func(context.Context) error { order += "?"; r := tc.checks[0]; tc.checks = tc.checks[1:]; return r },
				install: func(context.Context, reportSetup) error { order += "i"; return nil },
				pull:    func(context.Context, reportSetup) error { order += "p"; return nil },
			}
			err := prepareModel(t.Context(), deps, func(string, string) {})
			if (err != nil) != tc.fail || order != tc.want {
				t.Fatalf("%v %s", err, order)
			}
		})
	}
}
func TestAutoSetupIntegrity(t *testing.T) {
	const body = "setup"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	for _, b := range []string{body, "setupX", "setu", "other"} {
		if (checkedCopy(io.Discard, strings.NewReader(b), 5, digest) == nil) != (b == body) {
			t.Fatal(b)
		}
	}
}
func TestAutoPullStream(t *testing.T) {
	var label string
	report := func(l, d string) { label = l }
	progress := `{"status":"pulling","total":100000000,"completed":50000000}` + "\n"
	if err := readPull(strings.NewReader(progress+`{"status":"success"}`), report); err != nil || label != "Qwen 50%" {
		t.Fatal(label, err)
	}
	for _, tail := range []string{"", `{"error":"no space"}`, "invalid"} {
		if err := readPull(strings.NewReader(progress+tail), report); err == nil {
			t.Fatal("invalid pull accepted")
		}
	}
}
