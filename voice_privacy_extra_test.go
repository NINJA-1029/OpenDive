package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVoicePrivacyBeforeInputAndTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("blocked speech reached the provider")
	}))
	defer server.Close()
	p := Provider{Vendor: "local", Endpoint: server.URL, Model: "test", Key: "syntheticKey"}
	if err := checkProvider(p); err != nil {
		t.Fatal(err)
	}
	v := conversation{
		providerKey: p.Key,
		act: func(context.Context, Action, voiceFocus) error {
			t.Error("blocked speech reached desktop input")
			return nil
		},
		answer: func(context.Context, string, string) (string, error) {
			t.Error("blocked speech reached model dispatch")
			return "", nil
		},
	}
	for _, pair := range [][2]string{{"my pass", "word is meadow"}, {"synthetic", "Key"}, {"code 12", "34"}} {
		prior, q := pair[0], pair[1]
		if got := v.respond(t.Context(), "OpenDive "+q, prior, voiceFocus{}); got != privacyReply {
			t.Errorf("missed split secret %q / %q", prior, q)
		}
		if _, err := voiceAnswer(t.Context(), p, q, prior); err == nil {
			t.Error("provider accepted split secret")
		}
	}
	for _, phrase := range []string{
		"mi contraseña es mango", "मेरा पासवर्ड आम है", "என் கடவுச்சொல் மாம்பழம்",
		"١٢٣٤٥٦", "１２３４", "password is December 18 2026", "2026-02-30",
		"my key is " + p.Key,
	} {
		t.Run(phrase, func(t *testing.T) {
			for _, pair := range [][2]string{{phrase, ""}, {"describe the sky", phrase}} {
				q, prior := pair[0], pair[1]
				for _, prefix := range []string{"OpenDive ", "OpenDive type "} {
					if reply := v.respond(t.Context(), prefix+q, prior, voiceFocus{}); reply != privacyReply {
						t.Errorf("unexpected reply %q", reply)
					}
				}
				if _, err := voiceAnswer(t.Context(), p, q, prior); err == nil {
					t.Error("provider accepted sensitive text")
				}
			}
		})
	}
}

func TestVoiceAllowsCalendarQuestions(t *testing.T) {
	for _, question := range []string{"what day was 18 December 2026", "what day was December 18 2026", "what day was 2026-12-18"} {
		v := conversation{answer: func(_ context.Context, q, prior string) (string, error) {
			if q != question || prior != "on 2024-02-29" {
				t.Error("calendar context changed")
			}
			return "A calendar question", nil
		}}
		if got := v.respond(t.Context(), "OpenDive "+question, "on 2024-02-29", voiceFocus{}); got != "A calendar question" {
			t.Errorf("%q got %q", question, got)
		}
	}
}

func TestSpokenProviderRequiresSeparateConsent(t *testing.T) {
	for _, p := range []Provider{
		{Vendor: "local", Model: "test", Endpoint: "http://127.0.0.1:11434/v1"},
		{Vendor: "openai", Model: "test", Key: "testKey"},
		{Vendor: "codex"},
	} {
		r := request{Provider: p}
		if got, err := spokenProvider(r); err != nil || got != (Provider{Vendor: "offline"}) {
			t.Errorf("%s retained credentials or enabled voice without consent", p.Vendor)
		}
		r.Cloud = true
		if got, err := spokenProvider(r); err != nil || got != p {
			t.Errorf("%s did not use the selected provider", p.Vendor)
		}
	}
	if _, err := spokenProvider(request{Provider: Provider{Vendor: "local", Endpoint: "https://example.invalid", Model: "test"}, Cloud: true}); err == nil {
		t.Error("accepted invalid voice endpoint")
	}
}
