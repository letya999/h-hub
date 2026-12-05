package svc

import (
	"strings"
	"testing"

	"github.com/letya999/h-hub/shared/secretscan"
)

func TestSecretTextOrCaptionNeverEntersTelegramUpdate(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		"gh" + "p_" + strings.Repeat("sample", 5),
		"sk-" + "ant-" + strings.Repeat("sample", 5),
		"eyJ" + "fixture.verified.signed",
		"-----BEGIN PRIVATE " + "KEY-----\nfixture\n-----END PRIVATE KEY-----",
		"uZaL9mGpW1d0_QT8kNcvfD3hR2AgXy6B",
	} {
		raw := rawText(41, 7, 7, input)
		got := normalizeUpdate(raw)
		if got.Kind != "secret" || got.Text != "" {
			t.Fatal("a detected secret entered normal text intake")
		}
		raw.Message.Text, raw.Message.Caption = "", input
		raw.Message.Photo = []tgRawPhoto{{FileID: "fixture"}}
		got = normalizeUpdate(raw)
		if got.Kind != "secret" || got.Text != "" || got.FileID != "" {
			t.Fatal("a detected secret entered photo intake")
		}
	}
	if secretscan.Contains("Review commit 61e60db9c75c578b98a527fd4f02f10b4b919fc0") {
		t.Fatal("an ordinary hex revision was mistaken for a credential")
	}
}
