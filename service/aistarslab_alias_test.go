package service

import (
	"strings"
	"testing"
)

func TestBuildAistarslabPublicAliasStyles(t *testing.T) {
	up := "47:seedance-2.0"

	slug := BuildAistarslabPublicAlias(up, "xc", AistarslabAliasStyleSlug)
	if !strings.HasPrefix(slug, "xc-seedance-2.0-") {
		t.Fatalf("slug=%q", slug)
	}
	suffix := strings.TrimPrefix(slug, "xc-seedance-2.0-")
	if len(suffix) != DefaultAistarslabAliasHashLen {
		t.Fatalf("slug hash len=%d want %d, slug=%q", len(suffix), DefaultAistarslabAliasHashLen, slug)
	}
	if strings.Contains(slug, ":") {
		t.Fatalf("slug must not contain colon: %q", slug)
	}

	ch := BuildAistarslabPublicAlias(up, "gz", AistarslabAliasStyleChannelSlug)
	if ch != "gz-ch47-seedance-2.0" {
		t.Fatalf("channel_slug=%q", ch)
	}

	opaque := BuildAistarslabPublicAlias(up, "xc", AistarslabAliasStyleOpaque)
	if !strings.HasPrefix(opaque, "xc-") || strings.Contains(opaque, "seedance") || strings.Contains(opaque, "47") {
		t.Fatalf("opaque=%q", opaque)
	}

	if BuildAistarslabPublicAlias("test:face", "xc", AistarslabAliasStyleSlug) != "test:face" {
		t.Fatal("test models should stay unchanged")
	}
}

func TestBuildAistarslabAliasMapsStable(t *testing.T) {
	ids := []string{"47:seedance-2.0", "12:kling-demo", "47:seedance-2.0"}
	pub2up, up2pub := BuildAistarslabAliasMaps(ids, "xc", AistarslabAliasStyleSlug)
	if len(pub2up) != 2 || len(up2pub) != 2 {
		t.Fatalf("maps size pub=%d up=%d", len(pub2up), len(up2pub))
	}
	for up, pub := range up2pub {
		if pub2up[pub] != up {
			t.Fatalf("roundtrip failed for %q", up)
		}
		if strings.Contains(pub, ":") {
			t.Fatalf("public alias contains colon: %q", pub)
		}
	}
}

func TestRemapAistarslabPricesToPublicAliases(t *testing.T) {
	prices := []SyncedAistarslabPrice{
		{ModelID: "47:seedance-2.0", ModelPrice: 0.6},
		{ModelID: "unknown:x", ModelPrice: 0.1},
	}
	_, up2pub := BuildAistarslabAliasMaps([]string{"47:seedance-2.0"}, "xc", AistarslabAliasStyleSlug)
	out := RemapAistarslabPricesToPublicAliases(prices, up2pub)
	if out[0].ModelID == "47:seedance-2.0" || strings.Contains(out[0].ModelID, ":") {
		t.Fatalf("price model not remapped: %q", out[0].ModelID)
	}
	if out[1].ModelID != "unknown:x" {
		t.Fatalf("unmapped should keep original, got %q", out[1].ModelID)
	}
}
